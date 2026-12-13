//go:build (windows || darwin || linux) && (amd64 || arm64)

package widevine

import (
	"bytes"
	"math"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestABIStructLayouts(t *testing.T) {
	// CHECK_TYPE(SubsampleEntry, 8, 8)
	if got := unsafe.Sizeof(Subsample{}); got != 8 {
		t.Fatalf("sizeof(Subsample) = %d, want 8", got)
	}
	// CHECK_TYPE(InputBuffer_2, 64, 80) on 64-bit
	if got := unsafe.Sizeof(cInputBuffer2{}); got != 80 {
		t.Fatalf("sizeof(cInputBuffer2) = %d, want 80", got)
	}
	var in cInputBuffer2
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"data", unsafe.Offsetof(in.data), 0},
		{"dataSize", unsafe.Offsetof(in.dataSize), 8},
		{"encryptionScheme", unsafe.Offsetof(in.encryptionScheme), 12},
		{"keyID", unsafe.Offsetof(in.keyID), 16},
		{"keyIDSize", unsafe.Offsetof(in.keyIDSize), 24},
		{"iv", unsafe.Offsetof(in.iv), 32},
		{"ivSize", unsafe.Offsetof(in.ivSize), 40},
		{"subsamples", unsafe.Offsetof(in.subsamples), 48},
		{"numSubsamples", unsafe.Offsetof(in.numSubsamples), 56},
		{"cryptByteBlock", unsafe.Offsetof(in.cryptByteBlock), 64},
		{"skipByteBlock", unsafe.Offsetof(in.skipByteBlock), 68},
		{"timestamp", unsafe.Offsetof(in.timestamp), 72},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("offsetof(cInputBuffer2.%s) = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestWallTimeCallbackAndTrampolineAddr(t *testing.T) {
	initVtables()
	if wallTimeBitsFn == 0 {
		t.Fatal("wallTimeBitsFn not initialized")
	}
	if addr := wallTimeTrampolineAddr(); addr == 0 {
		t.Fatal("wallTimeTrampolineAddr() returned 0")
	}
	if hostVtable[2] != wallTimeTrampolineAddr() {
		t.Fatalf("hostVtable[2] = %#x, want %#x", hostVtable[2], wallTimeTrampolineAddr())
	}

	before := float64(time.Now().UnixNano()) / 1e9
	bits := uint64(callC(wallTimeBitsFn, 0))
	after := float64(time.Now().UnixNano()) / 1e9
	got := math.Float64frombits(bits)
	if got < before-1 || got > after+1 {
		t.Fatalf("wall time %f outside [%f, %f]", got, before, after)
	}
}

func TestVtableDispatchHostBufferBlock(t *testing.T) {
	initVtables()

	// Create a Host_11 object and verify GetCdmHostFunc + vtable callbacks via callC.
	id := allocObjID()
	obj := &cObject{
		vptr: uintptr(unsafe.Pointer(&hostVtable[0])),
		id:   id,
	}
	h := &cdmHost{id: id, version: cdmVersion11, obj: obj}
	h.pinner.Pin(obj)
	hostsMu.Lock()
	hostsMap[id] = h
	hostsMu.Unlock()
	defer func() {
		hostsMu.Lock()
		delete(hostsMap, id)
		hostsMu.Unlock()
		h.pinner.Unpin()
	}()

	hostPtr := uintptr(unsafe.Pointer(obj))

	// GetCdmHostFunc: wrong version returns 0, matching version returns hostPtr.
	if r := callC(getHostCB, cdmVersion10, hostPtr); r != 0 {
		t.Fatalf("GetCdmHost(10) = %#x, want 0", r)
	}
	if r := callC(getHostCB, cdmVersion11, hostPtr); r != hostPtr {
		t.Fatalf("GetCdmHost(11) = %#x, want %#x", r, hostPtr)
	}

	// [0] Host::Allocate(64) -> Buffer*
	bufPtr := callC(vtableSlot(hostPtr, 0), hostPtr, 64)
	if bufPtr == 0 {
		t.Fatal("Host::Allocate returned NULL")
	}
	if capVal := uint32(callC(vtableSlot(bufPtr, bufSlotCapacity), bufPtr)); capVal != 64 {
		t.Fatalf("Buffer::Capacity() = %d, want 64", capVal)
	}
	dataPtr := callC(vtableSlot(bufPtr, bufSlotData), bufPtr)
	if dataPtr == 0 {
		t.Fatal("Buffer::Data() returned NULL")
	}
	copy(unsafe.Slice((*byte)(ptrFromAddr(dataPtr)), 5), []byte("hello"))
	callC(vtableSlot(bufPtr, bufSlotSetSize), bufPtr, 5)
	if sz := uint32(callC(vtableSlot(bufPtr, bufSlotSize), bufPtr)); sz != 5 {
		t.Fatalf("Buffer::Size() = %d, want 5", sz)
	}

	// DecryptedBlock vtable dispatch.
	blk := newDecryptedBlock()
	defer blk.close()
	blkPtr := uintptr(unsafe.Pointer(blk.obj))
	callC(vtableSlot(blkPtr, 0), blkPtr, bufPtr)
	if got := callC(vtableSlot(blkPtr, 1), blkPtr); got != bufPtr {
		t.Fatalf("DecryptedBlock::DecryptedBuffer() = %#x, want %#x", got, bufPtr)
	}
	callC(vtableSlot(blkPtr, 2), blkPtr, 123456)
	if ts := int64(callC(vtableSlot(blkPtr, 3), blkPtr)); ts != 123456 {
		t.Fatalf("DecryptedBlock::Timestamp() = %d, want 123456", ts)
	}
	// Destroy buffer via vtable.
	callC(vtableSlot(bufPtr, bufSlotDestroy), bufPtr)

	// [1] SetTimer
	callC(vtableSlot(hostPtr, 1), hostPtr, 10, 0xdeadbeef)
	if len(h.timers) != 1 || h.timers[0].delayMS != 10 || h.timers[0].context != 0xdeadbeef {
		t.Fatalf("timers = %+v", h.timers)
	}

	// [3] OnInitialized(true)
	callC(vtableSlot(hostPtr, 3), hostPtr, 1)
	if !h.initialized || !h.initOK {
		t.Fatalf("OnInitialized state = (%v, %v)", h.initialized, h.initOK)
	}

	// [5] OnResolveNewSessionPromise
	sid := []byte("sess-42")
	var pin runtime.Pinner
	pin.Pin(&sid[0])
	callC(vtableSlot(hostPtr, 5), hostPtr, 1, uintptr(unsafe.Pointer(&sid[0])), uintptr(len(sid)))
	if h.sessionID != "sess-42" || !h.resolved {
		t.Fatalf("sessionID=%q resolved=%v", h.sessionID, h.resolved)
	}

	// [8] OnSessionMessage
	chal := []byte{0xde, 0xad, 0xbe, 0xef}
	pin.Pin(&chal[0])
	callC(vtableSlot(hostPtr, 8), hostPtr, uintptr(unsafe.Pointer(&sid[0])), uintptr(len(sid)), 0, uintptr(unsafe.Pointer(&chal[0])), uintptr(len(chal)))
	if !h.gotMessage || !bytes.Equal(h.challenge, chal) {
		t.Fatalf("gotMessage=%v challenge=%x", h.gotMessage, h.challenge)
	}

	// [9] OnSessionKeysChange
	callC(vtableSlot(hostPtr, 9), hostPtr, uintptr(unsafe.Pointer(&sid[0])), uintptr(len(sid)), 1, 0, 0)
	if !h.keysChanged {
		t.Fatal("OnSessionKeysChange did not set keysChanged")
	}

	// [7] OnRejectPromise
	errText := []byte("license refused")
	pin.Pin(&errText[0])
	callC(vtableSlot(hostPtr, 7), hostPtr, 2, 1, 99, uintptr(unsafe.Pointer(&errText[0])), uintptr(len(errText)))
	pin.Unpin()
	if !h.rejected || h.errMsg != "license refused" {
		t.Fatalf("rejected=%v errMsg=%q", h.rejected, h.errMsg)
	}

	// [10] OnExpirationChange, [16] CreateFileIO (-> NULL), [18] ReportMetrics
	callC(vtableSlot(hostPtr, 10), hostPtr, 0, 0, 0)
	if fio := callC(vtableSlot(hostPtr, 16), hostPtr, 0); fio != 0 {
		t.Fatalf("CreateFileIO = %#x, want 0", fio)
	}
	callC(vtableSlot(hostPtr, 18), hostPtr, 0, 123)
}
