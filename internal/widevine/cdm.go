//go:build (windows || darwin || linux) && (amd64 || arm64)

package widevine

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Supported reports whether this OS/architecture has the pure-Go Widevine CDM host.
func Supported() bool { return true }

// wallTimeBitsFn holds the native callback pointer returning IEEE-754 float64
// bits of the current Unix wall time in seconds. Read by wallTimeTrampoline in .s.
var wallTimeBitsFn uintptr

func wallTimeTrampolineAddr() uintptr

// Chromium cdm::ContentDecryptionModule / cdm::Host interface constants.
const (
	cdmVersion10 = 10
	cdmVersion11 = 11

	widevineKeySystem = "com.widevine.alpha"

	sessionTypeTemporary = 0 // cdm::SessionType::kTemporary
	initDataTypeCenc     = 0 // cdm::InitDataType::kCenc
	encryptionSchemeCenc = 1 // cdm::EncryptionScheme::kCenc

	// cdm::Status values
	cdmStatusSuccess                = 0
	cdmStatusNeedMoreData           = 1
	cdmStatusNoKey                  = 2
	cdmStatusInitializationError    = 3
	cdmStatusDecryptError           = 4
	cdmStatusDecodeError            = 5
	cdmStatusDeferredInitialization = 6

	// cdm::ContentDecryptionModule_10 and _11 vtable slot indices
	// (identical between _10 and _11, and between MSVC and Itanium ABIs).
	cdmSlotInitialize                      = 0
	cdmSlotCreateSessionAndGenerateRequest = 3
	cdmSlotUpdateSession                   = 5
	cdmSlotTimerExpired                    = 8
	cdmSlotDecrypt                         = 9
	cdmSlotDestroy                         = 19

	// cdm::Buffer vtable slot indices.
	bufSlotDestroy  = 0
	bufSlotCapacity = 1
	bufSlotData     = 2
	bufSlotSetSize  = 3
	bufSlotSize     = 4
)

// cInputBuffer2 matches cdm::InputBuffer_2 (CHECK_TYPE(InputBuffer_2, 64, 80)).
type cInputBuffer2 struct {
	data             uintptr // const uint8_t*
	dataSize         uint32
	encryptionScheme uint32  // cdm::EncryptionScheme
	keyID            uintptr // const uint8_t*
	keyIDSize        uint32
	_pad0            uint32
	iv               uintptr // const uint8_t*
	ivSize           uint32
	_pad1            uint32
	subsamples       uintptr // const cdm::SubsampleEntry*
	numSubsamples    uint32
	_pad2            uint32
	cryptByteBlock   uint32 // cdm::Pattern
	skipByteBlock    uint32
	timestamp        int64
}

// cObject is the pointer-free native header for our C++ Host, Buffer, and
// DecryptedBlock objects: [0] is the C++ vtable pointer, [1] is an opaque
// registry ID mapping back to the Go struct without storing Go pointers in C memory.
type cObject struct {
	vptr uintptr
	id   uintptr
}

type cdmTimer struct {
	delayMS int64
	context uintptr
}

// cdmHost holds the Go-side state for one cdm::Host_10 / cdm::Host_11 instance.
type cdmHost struct {
	id      uintptr
	version int32
	obj     *cObject
	pinner  runtime.Pinner

	stateMu     sync.Mutex
	initialized bool
	initOK      bool
	sessionID   string
	gotMessage  bool
	challenge   []byte
	rejected    bool
	errMsg      string
	keysChanged bool
	resolved    bool
	timers      []cdmTimer
}

// heapBuf backs a cdm::Buffer allocated by Host::Allocate.
type heapBuf struct {
	id     uintptr
	obj    *cObject
	data   []byte
	size   uint32
	pinner runtime.Pinner
}

// decryptedBlock backs a cdm::DecryptedBlock passed to cdm::Decrypt.
type decryptedBlock struct {
	id        uintptr
	obj       *cObject
	buf       uintptr
	timestamp int64
	pinner    runtime.Pinner
}

var (
	vtableOnce   sync.Once
	hostVtable   [21]uintptr // 19 Host_11 methods + 2 virtual dtor slots (covers MSVC & Itanium)
	bufferVtable [7]uintptr  // 5 Buffer methods + 2 virtual dtor slots
	blockVtable  [6]uintptr  // 4 DecryptedBlock methods + 2 virtual dtor slots
	getHostCB    uintptr

	nextObjID atomic.Uintptr
	hostsMu   sync.RWMutex
	hostsMap  = map[uintptr]*cdmHost{}

	bufsMu  sync.RWMutex
	bufsMap = map[uintptr]*heapBuf{}

	blocksMu  sync.RWMutex
	blocksMap = map[uintptr]*decryptedBlock{}

	initLibsMu sync.Mutex
	initLibs   = map[uintptr]bool{}
)

func initVtables() {
	vtableOnce.Do(func() {
		wallTimeBitsFn = newCallback(cbGetCurrentWallTimeBits)
		noop := newCallback(cbNoop)
		noop1 := newCallback(cbNoop1)
		noop2 := newCallback(cbNoop2)
		noop3 := newCallback(cbNoop3)
		noop4 := newCallback(cbNoop4)

		// cdm::Buffer vtable (content_decryption_module.h:466-483):
		// [0] Destroy()
		// [1] Capacity()
		// [2] Data()
		// [3] SetSize(uint32)
		// [4] Size()
		// [5..6] ~Buffer() (1 slot on MSVC, 2 on Itanium)
		bufferVtable = [7]uintptr{
			newCallback(cbBufDestroy),
			newCallback(cbBufCapacity),
			newCallback(cbBufData),
			newCallback(cbBufSetSize),
			newCallback(cbBufSize),
			noop,
			noop,
		}

		// cdm::DecryptedBlock vtable (content_decryption_module.h:486-499):
		// [0] SetDecryptedBuffer(Buffer*)
		// [1] DecryptedBuffer()
		// [2] SetTimestamp(int64)
		// [3] Timestamp()
		// [4..5] ~DecryptedBlock()
		blockVtable = [6]uintptr{
			newCallback(cbBlockSetBuffer),
			newCallback(cbBlockGetBuffer),
			newCallback(cbBlockSetTimestamp),
			newCallback(cbBlockGetTimestamp),
			noop,
			noop,
		}

		// cdm::Host_10 & cdm::Host_11 vtable (content_decryption_module.h:1357-1632):
		// [0]  Allocate(uint32_t capacity) -> Buffer*
		// [1]  SetTimer(int64_t delay_ms, void* context)
		// [2]  GetCurrentWallTime() -> Time (double in XMM0/D0 via asm trampoline)
		// [3]  OnInitialized(bool success)
		// [4]  OnResolveKeyStatusPromise(uint32_t, KeyStatus)
		// [5]  OnResolveNewSessionPromise(uint32_t, const char*, uint32_t)
		// [6]  OnResolvePromise(uint32_t)
		// [7]  OnRejectPromise(uint32_t, Exception, uint32_t, const char*, uint32_t)
		// [8]  OnSessionMessage(const char*, uint32_t, MessageType, const char*, uint32_t)
		// [9]  OnSessionKeysChange(const char*, uint32_t, bool, const KeyInformation*, uint32_t)
		// [10] OnExpirationChange(const char*, uint32_t, Time)
		// [11] OnSessionClosed(const char*, uint32_t)
		// [12] SendPlatformChallenge(const char*, uint32_t, const char*, uint32_t)
		// [13] EnableOutputProtection(uint32_t)
		// [14] QueryOutputProtectionStatus()
		// [15] OnDeferredInitializationDone(StreamType, Status)
		// [16] CreateFileIO(FileIOClient*) -> FileIO* (returns NULL)
		// [17] RequestStorageId(uint32_t)
		// [18] ReportMetrics(MetricName, uint64_t) [Host_11] / ~Host_10() [Host_10]
		// [19..20] ~Host_11()
		hostVtable = [21]uintptr{
			newCallback(cbHostAllocate),
			newCallback(cbHostSetTimer),
			wallTimeTrampolineAddr(),
			newCallback(cbHostOnInitialized),
			newCallback(cbHostOnResolveKeyStatus),
			newCallback(cbHostOnResolveNewSession),
			newCallback(cbHostOnResolvePromise),
			newCallback(cbHostOnRejectPromise),
			newCallback(cbHostOnSessionMessage),
			newCallback(cbHostOnSessionKeysChange),
			noop3, // OnExpirationChange(this, sid, sidLen, double)
			noop2, // OnSessionClosed(this, sid, sidLen)
			noop4, // SendPlatformChallenge(this, svc, svcLen, chal, chalLen)
			noop1, // EnableOutputProtection(this, mask)
			noop,  // QueryOutputProtectionStatus(this)
			noop2, // OnDeferredInitializationDone(this, streamType, status)
			noop1, // CreateFileIO(this, client) -> NULL (0)
			noop1, // RequestStorageId(this, version)
			noop2, // ReportMetrics(this, metricName, value) / ~Host_10
			noop,  // ~Host_11 (complete / scalar deleting)
			noop,  // ~Host_11 (Itanium deleting)
		}

		getHostCB = newCallback(cbGetCdmHost)
	})
}

func allocObjID() uintptr {
	return nextObjID.Add(1)
}

// ptrFromAddr converts an unmanaged C++ address or runtime.Pinner-pinned address
// into an unsafe.Pointer for reading/writing across the CDM ABI boundary.
//
//go:nosplit
func ptrFromAddr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func lookupHost(this uintptr) *cdmHost {
	if this == 0 {
		return nil
	}
	id := (*cObject)(ptrFromAddr(this)).id
	hostsMu.RLock()
	h := hostsMap[id]
	hostsMu.RUnlock()
	return h
}

func lookupBuf(this uintptr) *heapBuf {
	if this == 0 {
		return nil
	}
	id := (*cObject)(ptrFromAddr(this)).id
	bufsMu.RLock()
	b := bufsMap[id]
	bufsMu.RUnlock()
	return b
}

func lookupBlock(this uintptr) *decryptedBlock {
	if this == 0 {
		return nil
	}
	id := (*cObject)(ptrFromAddr(this)).id
	blocksMu.RLock()
	blk := blocksMap[id]
	blocksMu.RUnlock()
	return blk
}

// --- Generic no-op callbacks ---

func cbNoop(this uintptr) uintptr                         { return 0 }
func cbNoop1(this, _ uintptr) uintptr                     { return 0 }
func cbNoop2(this, _, _ uintptr) uintptr                  { return 0 }
func cbNoop3(this, _, _, _ uintptr) uintptr               { return 0 }
func cbNoop4(this, _, _, _, _ uintptr) uintptr            { return 0 }

// --- GetCdmHostFunc callback ---

func cbGetCdmHost(version, userData uintptr) uintptr {
	h := lookupHost(userData)
	if h == nil || int32(version) != h.version {
		return 0
	}
	return userData
}

// --- cdm::Buffer callbacks ---

func newHeapBuf(capacity uint32) *heapBuf {
	allocSize := int(capacity)
	if allocSize == 0 {
		allocSize = 1 // ensure Data() is always non-null
	}
	id := allocObjID()
	obj := &cObject{
		vptr: uintptr(unsafe.Pointer(&bufferVtable[0])),
		id:   id,
	}
	b := &heapBuf{
		id:   id,
		obj:  obj,
		data: make([]byte, allocSize),
	}
	b.pinner.Pin(obj)
	b.pinner.Pin(&b.data[0])
	bufsMu.Lock()
	bufsMap[id] = b
	bufsMu.Unlock()
	return b
}

func cbBufDestroy(this uintptr) uintptr {
	if this == 0 {
		return 0
	}
	id := (*cObject)(ptrFromAddr(this)).id
	bufsMu.Lock()
	b := bufsMap[id]
	delete(bufsMap, id)
	bufsMu.Unlock()
	if b != nil {
		b.pinner.Unpin()
	}
	return 0
}

func cbBufCapacity(this uintptr) uintptr {
	if b := lookupBuf(this); b != nil {
		return uintptr(len(b.data))
	}
	return 0
}

func cbBufData(this uintptr) uintptr {
	if b := lookupBuf(this); b != nil && len(b.data) > 0 {
		return uintptr(unsafe.Pointer(&b.data[0]))
	}
	return 0
}

func cbBufSetSize(this, size uintptr) uintptr {
	if b := lookupBuf(this); b != nil {
		sz := uint32(size)
		if int(sz) > len(b.data) {
			sz = uint32(len(b.data))
		}
		b.size = sz
	}
	return 0
}

func cbBufSize(this uintptr) uintptr {
	if b := lookupBuf(this); b != nil {
		return uintptr(b.size)
	}
	return 0
}

// --- cdm::DecryptedBlock callbacks ---

func newDecryptedBlock() *decryptedBlock {
	id := allocObjID()
	obj := &cObject{
		vptr: uintptr(unsafe.Pointer(&blockVtable[0])),
		id:   id,
	}
	blk := &decryptedBlock{
		id:  id,
		obj: obj,
	}
	blk.pinner.Pin(obj)
	blocksMu.Lock()
	blocksMap[id] = blk
	blocksMu.Unlock()
	return blk
}

func (blk *decryptedBlock) close() {
	blocksMu.Lock()
	delete(blocksMap, blk.id)
	blocksMu.Unlock()
	blk.pinner.Unpin()
}

func cbBlockSetBuffer(this, buf uintptr) uintptr {
	if blk := lookupBlock(this); blk != nil {
		blk.buf = buf
	}
	return 0
}

func cbBlockGetBuffer(this uintptr) uintptr {
	if blk := lookupBlock(this); blk != nil {
		return blk.buf
	}
	return 0
}

func cbBlockSetTimestamp(this, ts uintptr) uintptr {
	if blk := lookupBlock(this); blk != nil {
		blk.timestamp = int64(ts)
	}
	return 0
}

func cbBlockGetTimestamp(this uintptr) uintptr {
	if blk := lookupBlock(this); blk != nil {
		return uintptr(blk.timestamp)
	}
	return 0
}

// --- cdm::Host callbacks ---

func cbHostAllocate(this, capacity uintptr) uintptr {
	b := newHeapBuf(uint32(capacity))
	return uintptr(unsafe.Pointer(b.obj))
}

func cbHostSetTimer(this, delayMS, ctx uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		h.stateMu.Lock()
		h.timers = append(h.timers, cdmTimer{delayMS: int64(delayMS), context: ctx})
		h.stateMu.Unlock()
	}
	return 0
}

func cbGetCurrentWallTimeBits(this uintptr) uintptr {
	secs := float64(time.Now().UnixNano()) / 1e9
	return uintptr(math.Float64bits(secs))
}

func cbHostOnInitialized(this, success uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		h.stateMu.Lock()
		h.initialized = true
		h.initOK = (byte(success) != 0)
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnResolveKeyStatus(this, promiseID, status uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		h.stateMu.Lock()
		h.resolved = true
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnResolveNewSession(this, promiseID, sidPtr, sidLen uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		var sid string
		if sidPtr != 0 && uint32(sidLen) > 0 {
			sid = string(unsafe.Slice((*byte)(ptrFromAddr(sidPtr)), int(uint32(sidLen))))
		}
		h.stateMu.Lock()
		h.sessionID = sid
		h.resolved = true
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnResolvePromise(this, promiseID uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		h.stateMu.Lock()
		h.resolved = true
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnRejectPromise(this, promiseID, exception, sysCode, msgPtr, msgLen uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		var msg string
		if msgPtr != 0 && uint32(msgLen) > 0 {
			msg = string(unsafe.Slice((*byte)(ptrFromAddr(msgPtr)), int(uint32(msgLen))))
		}
		h.stateMu.Lock()
		h.rejected = true
		if msg != "" {
			h.errMsg = msg
		} else {
			h.errMsg = fmt.Sprintf("exception=%d system_code=%d", uint32(exception), uint32(sysCode))
		}
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnSessionMessage(this, sidPtr, sidLen, msgType, msgPtr, msgLen uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		n := int(uint32(msgLen))
		var data []byte
		if msgPtr != 0 && n > 0 {
			data = make([]byte, n)
			copy(data, unsafe.Slice((*byte)(ptrFromAddr(msgPtr)), n))
		}
		h.stateMu.Lock()
		h.gotMessage = true
		h.challenge = data
		h.stateMu.Unlock()
	}
	return 0
}

func cbHostOnSessionKeysChange(this, sidPtr, sidLen, hasAdditional, keysInfo, keysCount uintptr) uintptr {
	if h := lookupHost(this); h != nil {
		h.stateMu.Lock()
		h.keysChanged = true
		h.stateMu.Unlock()
	}
	return 0
}

// vtableSlot reads virtual method function pointer slot `idx` from a C++ object pointer.
func vtableSlot(objPtr uintptr, idx uintptr) uintptr {
	vptr := *(*uintptr)(ptrFromAddr(objPtr))
	return *(*uintptr)(unsafe.Add(ptrFromAddr(vptr), idx*unsafe.Sizeof(uintptr(0))))
}

// Cdm is an open Widevine Content Decryption Module session driven in pure Go
// through the official Chromium CDM ABI (ContentDecryptionModule_11 or _10).
type Cdm struct {
	mu          sync.Mutex
	closed      bool
	cdmPtr      uintptr
	host        *cdmHost
	nextPromise uint32
}

// Open loads the Widevine CDM library at path (or the discovered system CDM when
// path is empty), initializes it, and returns a ready-to-use Cdm handle.
func Open(path string) (*Cdm, error) {
	if path == "" {
		found := Find()
		if found == nil {
			return nil, errors.New("widevine: no Widevine CDM module found")
		}
		path = found.Path
	}

	initVtables()

	lib, err := openLibrary(path)
	if err != nil {
		return nil, fmt.Errorf("widevine: cannot load CDM %q: %w", path, err)
	}

	initSym, err := librarySymbol(lib, "InitializeCdmModule_4")
	if err != nil || initSym == 0 {
		return nil, errors.New("widevine: module does not export InitializeCdmModule_4")
	}
	createSym, err := librarySymbol(lib, "CreateCdmInstance")
	if err != nil || createSym == 0 {
		return nil, errors.New("widevine: module does not export CreateCdmInstance")
	}

	initLibsMu.Lock()
	if !initLibs[lib] {
		callC(initSym)
		initLibs[lib] = true
	}
	initLibsMu.Unlock()

	c, err := createInstance(createSym, cdmVersion11)
	if err != nil {
		c, err = createInstance(createSym, cdmVersion10)
	}
	if err != nil {
		return nil, err
	}

	// Initialize(allow_distinctive_identifier=false, allow_persistent_state=false, use_hw_secure_codecs=false)
	callC(vtableSlot(c.cdmPtr, cdmSlotInitialize), c.cdmPtr, 0, 0, 0)
	for i := 0; i < 200; i++ {
		c.host.stateMu.Lock()
		done := c.host.initialized
		c.host.stateMu.Unlock()
		if done {
			break
		}
		if !c.fireTimers() {
			time.Sleep(time.Millisecond)
		}
	}

	c.host.stateMu.Lock()
	initialized := c.host.initialized
	initOK := c.host.initOK
	c.host.stateMu.Unlock()
	if !initialized || !initOK {
		c.Close()
		return nil, errors.New("widevine: CDM instance failed to initialize")
	}
	return c, nil
}

func createInstance(createSym uintptr, version int32) (*Cdm, error) {
	id := allocObjID()
	obj := &cObject{
		vptr: uintptr(unsafe.Pointer(&hostVtable[0])),
		id:   id,
	}
	h := &cdmHost{
		id:      id,
		version: version,
		obj:     obj,
	}
	h.pinner.Pin(obj)
	hostsMu.Lock()
	hostsMap[id] = h
	hostsMu.Unlock()

	ksBytes := []byte(widevineKeySystem)
	var pinner runtime.Pinner
	pinner.Pin(&ksBytes[0])
	defer pinner.Unpin()

	inst := callC(
		createSym,
		uintptr(version),
		uintptr(unsafe.Pointer(&ksBytes[0])),
		uintptr(len(ksBytes)),
		getHostCB,
		uintptr(unsafe.Pointer(obj)),
	)
	if inst == 0 {
		hostsMu.Lock()
		delete(hostsMap, id)
		hostsMu.Unlock()
		h.pinner.Unpin()
		return nil, fmt.Errorf("widevine: CreateCdmInstance rejected interface version %d", version)
	}

	return &Cdm{
		cdmPtr:      inst,
		host:        h,
		nextPromise: 1,
	}, nil
}

func (c *Cdm) fireTimers() bool {
	c.host.stateMu.Lock()
	timers := c.host.timers
	c.host.timers = nil
	c.host.stateMu.Unlock()
	if len(timers) == 0 {
		return false
	}
	fn := vtableSlot(c.cdmPtr, cdmSlotTimerExpired)
	for _, t := range timers {
		callC(fn, c.cdmPtr, t.context)
	}
	return true
}

// Challenge creates a temporary CDM session for initData (a CENC pssh box)
// and returns the raw Widevine license challenge bytes to send to the license server.
func (c *Cdm) Challenge(initData []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.cdmPtr == 0 {
		return nil, errors.New("widevine: CDM is closed")
	}
	if len(initData) == 0 {
		return nil, errors.New("widevine: empty init data")
	}

	c.host.stateMu.Lock()
	c.host.gotMessage = false
	c.host.rejected = false
	c.host.errMsg = ""
	c.host.challenge = nil
	c.host.stateMu.Unlock()

	promiseID := c.nextPromise
	c.nextPromise++

	var pinner runtime.Pinner
	pinner.Pin(&initData[0])
	defer pinner.Unpin()

	callC(
		vtableSlot(c.cdmPtr, cdmSlotCreateSessionAndGenerateRequest),
		c.cdmPtr,
		uintptr(promiseID),
		uintptr(sessionTypeTemporary),
		uintptr(initDataTypeCenc),
		uintptr(unsafe.Pointer(&initData[0])),
		uintptr(len(initData)),
	)

	for i := 0; i < 500; i++ {
		c.host.stateMu.Lock()
		done := c.host.gotMessage || c.host.rejected
		c.host.stateMu.Unlock()
		if done {
			break
		}
		if !c.fireTimers() {
			time.Sleep(time.Millisecond)
		}
	}

	c.host.stateMu.Lock()
	rejected := c.host.rejected
	errMsg := c.host.errMsg
	got := c.host.gotMessage
	out := append([]byte(nil), c.host.challenge...)
	c.host.stateMu.Unlock()

	if rejected {
		return nil, fmt.Errorf("widevine: CDM rejected challenge request: %s", errMsg)
	}
	if !got {
		return nil, errors.New("widevine: CDM produced no license challenge")
	}
	return out, nil
}

// Accept feeds the license response from the license server into the active CDM session.
func (c *Cdm) Accept(license []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.cdmPtr == 0 {
		return errors.New("widevine: CDM is closed")
	}
	if len(license) == 0 {
		return errors.New("widevine: empty license")
	}

	c.host.stateMu.Lock()
	sid := c.host.sessionID
	c.host.keysChanged = false
	c.host.rejected = false
	c.host.errMsg = ""
	c.host.stateMu.Unlock()

	if sid == "" {
		return errors.New("widevine: no active session ID (call Challenge first)")
	}

	sidBytes := []byte(sid)
	promiseID := c.nextPromise
	c.nextPromise++

	var pinner runtime.Pinner
	pinner.Pin(&sidBytes[0])
	pinner.Pin(&license[0])
	defer pinner.Unpin()

	callC(
		vtableSlot(c.cdmPtr, cdmSlotUpdateSession),
		c.cdmPtr,
		uintptr(promiseID),
		uintptr(unsafe.Pointer(&sidBytes[0])),
		uintptr(len(sidBytes)),
		uintptr(unsafe.Pointer(&license[0])),
		uintptr(len(license)),
	)

	for i := 0; i < 500; i++ {
		c.host.stateMu.Lock()
		done := c.host.keysChanged || c.host.rejected
		c.host.stateMu.Unlock()
		if done {
			break
		}
		if !c.fireTimers() {
			time.Sleep(time.Millisecond)
		}
	}

	c.host.stateMu.Lock()
	rejected := c.host.rejected
	errMsg := c.host.errMsg
	keysChanged := c.host.keysChanged
	c.host.stateMu.Unlock()

	if rejected {
		return fmt.Errorf("widevine: CDM rejected license update: %s", errMsg)
	}
	if !keysChanged {
		return errors.New("widevine: CDM did not load keys from license")
	}
	return nil
}

// Decrypt decrypts one CENC sample using the keys loaded into the CDM session.
// Plaintext stays strictly in memory and is returned to the caller for immediate playback.
func (c *Cdm) Decrypt(data, keyID, iv []byte, subs []Subsample) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.cdmPtr == 0 {
		return nil, errors.New("widevine: CDM is closed")
	}
	if len(data) == 0 {
		return nil, nil
	}

	var pinner runtime.Pinner
	defer pinner.Unpin()

	in := &cInputBuffer2{
		data:             uintptr(unsafe.Pointer(&data[0])),
		dataSize:         uint32(len(data)),
		encryptionScheme: encryptionSchemeCenc,
	}
	pinner.Pin(&data[0])
	pinner.Pin(in)

	if len(keyID) > 0 {
		pinner.Pin(&keyID[0])
		in.keyID = uintptr(unsafe.Pointer(&keyID[0]))
		in.keyIDSize = uint32(len(keyID))
	}
	if len(iv) > 0 {
		pinner.Pin(&iv[0])
		in.iv = uintptr(unsafe.Pointer(&iv[0]))
		in.ivSize = uint32(len(iv))
	}
	if len(subs) > 0 {
		pinner.Pin(&subs[0])
		in.subsamples = uintptr(unsafe.Pointer(&subs[0]))
		in.numSubsamples = uint32(len(subs))
	}

	blk := newDecryptedBlock()
	defer blk.close()

	status := uint32(callC(
		vtableSlot(c.cdmPtr, cdmSlotDecrypt),
		c.cdmPtr,
		uintptr(unsafe.Pointer(in)),
		uintptr(unsafe.Pointer(blk.obj)),
	))
	if status != cdmStatusSuccess {
		if blk.buf != 0 {
			callC(vtableSlot(blk.buf, bufSlotDestroy), blk.buf)
		}
		return nil, fmt.Errorf("widevine: CDM decrypt failed (%s)", cdmStatusString(status))
	}
	if blk.buf == 0 {
		return nil, errors.New("widevine: CDM returned no decrypted buffer")
	}

	bufPtr := blk.buf
	defer callC(vtableSlot(bufPtr, bufSlotDestroy), bufPtr)

	outSize := int(uint32(callC(vtableSlot(bufPtr, bufSlotSize), bufPtr)))
	if outSize == 0 {
		return []byte{}, nil
	}
	dataPtr := callC(vtableSlot(bufPtr, bufSlotData), bufPtr)
	if dataPtr == 0 {
		return nil, errors.New("widevine: CDM returned null decrypted data pointer")
	}
	out := make([]byte, outSize)
	copy(out, unsafe.Slice((*byte)(ptrFromAddr(dataPtr)), outSize))
	return out, nil
}

// Close destroys the CDM instance and releases host resources.
func (c *Cdm) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	if c.cdmPtr != 0 {
		callC(vtableSlot(c.cdmPtr, cdmSlotDestroy), c.cdmPtr)
		c.cdmPtr = 0
	}
	if c.host != nil {
		hostsMu.Lock()
		delete(hostsMap, c.host.id)
		hostsMu.Unlock()
		c.host.pinner.Unpin()
		c.host = nil
	}
}

func cdmStatusString(s uint32) string {
	switch s {
	case cdmStatusSuccess:
		return "kSuccess"
	case cdmStatusNeedMoreData:
		return "kNeedMoreData"
	case cdmStatusNoKey:
		return "kNoKey"
	case cdmStatusInitializationError:
		return "kInitializationError"
	case cdmStatusDecryptError:
		return "kDecryptError"
	case cdmStatusDecodeError:
		return "kDecodeError"
	case cdmStatusDeferredInitialization:
		return "kDeferredInitialization"
	default:
		return fmt.Sprintf("status=%d", s)
	}
}
