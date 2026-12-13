package deezer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bitchord/internal/music"
)

const (
	testARL        = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testRotatedARL = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

type fakeDeezer struct {
	t   *testing.T
	srv *httptest.Server

	mu              sync.Mutex
	activeUserID    string
	activeUserName  string
	planLossless    bool
	planHQ          bool
	familyEnabled   bool
	apiToken        string
	expireTokenOnce bool
	rotateARLOnce   bool
	quotaOnce       bool
	cdnExpireOnce   bool
	cdnURLVersion   int
	licensedFormats map[string]bool
	playlistOrder   []string
	likedActions    []string
	albumActions    []string
	artistActions   []string
	playlistActions []string
	lastMediaFmts   []string
	cdnPlain        []byte
	cdnTrackKey     [16]byte
}

func newFakeDeezer(t *testing.T) *fakeDeezer {
	t.Helper()
	f := &fakeDeezer{
		t:              t,
		activeUserID:   "1001",
		activeUserName: "Alice",
		planLossless:   true,
		planHQ:         true,
		apiToken:       "tok-v1",
		licensedFormats: map[string]bool{
			"FLAC":     true,
			"MP3_320":  true,
			"MP3_128":  true,
			"MP3_MISC": true,
		},
		playlistOrder: []string{"11", "22", "33"},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDeezer) newSource(dir string, signIn WebSignInFunc) *Source {
	s, err := New(dir, signIn)
	if err != nil {
		f.t.Fatalf("New: %v", err)
	}
	s.c.gatewayURL = f.srv.URL + "/ajax/gw-light.php"
	s.c.publicURL = f.srv.URL + "/public"
	s.c.mediaURL = f.srv.URL + "/media/v1/get_url"
	s.c.webPlayerURL = f.srv.URL + "/en/channels/explore/"
	s.c.pace = 0
	s.c.backoff = time.Millisecond
	s.c.sleep = func(time.Duration) {}
	f.t.Cleanup(s.relay.close)
	return s
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeDeezer) handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/ajax/gw-light.php":
		f.handleGateway(w, r)
	case strings.HasPrefix(r.URL.Path, "/public/"):
		f.handlePublic(w, r)
	case r.URL.Path == "/media/v1/get_url":
		f.handleMedia(w, r)
	case r.URL.Path == "/en/channels/explore/":
		_, _ = w.Write([]byte(`<html><script src="` + f.srv.URL + `/assets/app-web.test.js"></script></html>`))
	case r.URL.Path == "/assets/app-web.test.js":
		_, _ = w.Write([]byte(`var a="0x61%2C0x39%2C0x76%2C0x30%2C0x77%2C0x35%2C0x65%2C0x67";var b="0x31%2C0x6e%2C0x66%2C0x7a%2C0x63%2C0x38%2C0x6c%2C0x34";`))
	case strings.HasPrefix(r.URL.Path, "/cdn/"):
		f.handleCDN(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeDeezer) handleGateway(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Query().Get("method")
	apiToken := r.URL.Query().Get("api_token")
	cookie := r.Header.Get("Cookie")

	var body map[string]any
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			_ = json.Unmarshal(b, &body)
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if method == "deezer.ping" {
		w.Header().Add("Set-Cookie", "sid=sid-123; Path=/")
		writeJSON(w, map[string]any{
			"error":   []any{},
			"results": map[string]any{"SESSION": "sid-123"},
		})
		return
	}

	if method == "deezer.getUserData" {
		if f.rotateARLOnce {
			f.rotateARLOnce = false
			w.Header().Add("Set-Cookie", "arl="+testRotatedARL+"; Path=/")
		}
		uid := f.activeUserID
		name := f.activeUserName
		if !strings.Contains(cookie, "arl=") {
			uid = "0"
			name = ""
		}
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"checkForm": f.apiToken,
				"COUNTRY":   "US",
				"USER": map[string]any{
					"USER_ID":        uid,
					"BLOG_NAME":      name,
					"USER_PICTURE":   "a1b2c3d4",
					"LOVEDTRACKS_ID": "99001",
					"MULTI_ACCOUNT":  map[string]any{"ENABLED": f.familyEnabled},
					"OPTIONS": map[string]any{
						"license_token":   "lic-abc",
						"web_lossless":    f.planLossless,
						"mobile_lossless": f.planLossless,
						"web_hq":          f.planHQ,
						"mobile_hq":       f.planHQ,
					},
				},
			},
		})
		return
	}

	if f.expireTokenOnce && apiToken == "tok-v1" {
		f.expireTokenOnce = false
		f.apiToken = "tok-v2"
		writeJSON(w, map[string]any{
			"error":   map[string]any{"VALID_TOKEN_REQUIRED": "Invalid CSRF token"},
			"results": map[string]any{},
		})
		return
	}

	switch method {
	case "deezer.getChildAccounts":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": []any{
				map[string]any{
					"USER_ID":      "1001",
					"BLOG_NAME":    "Alice",
					"EXTRA_FAMILY": map[string]any{"IS_LOGGABLE_AS": true, "CAPTION": "Admin"},
				},
				map[string]any{
					"USER_ID":      "1002",
					"BLOG_NAME":    "Bob",
					"EXTRA_FAMILY": map[string]any{"IS_LOGGABLE_AS": true, "CAPTION": "Member"},
				},
			},
		})
	case "user.loginMulti":
		f.activeUserID = "1002"
		f.activeUserName = "Bob"
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "deezer.userAutolog":
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "deezer.pageProfile":
		tab, _ := body["tab"].(string)
		switch tab {
		case "playlists":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"TAB": map[string]any{
						"playlists": map[string]any{
							"data": []any{
								map[string]any{
									"PLAYLIST_ID":      "99001",
									"TITLE":            "Loved Tracks",
									"PARENT_USER_ID":   f.activeUserID,
									"PARENT_USERNAME":  f.activeUserName,
									"NB_SONG":          2,
									"PLAYLIST_PICTURE": "aa11",
									"PICTURE_TYPE":     "cover",
								},
								map[string]any{
									"PLAYLIST_ID":      "501",
									"TITLE":            "My Mix",
									"PARENT_USER_ID":   f.activeUserID,
									"PARENT_USERNAME":  f.activeUserName,
									"NB_SONG":          3,
									"PLAYLIST_PICTURE": "bb22",
									"PICTURE_TYPE":     "playlist",
								},
								map[string]any{
									"PLAYLIST_ID":      "502",
									"TITLE":            "Curated",
									"PARENT_USER_ID":   "9999",
									"PARENT_USERNAME":  "Deezer",
									"NB_SONG":          10,
									"PLAYLIST_PICTURE": "cc33",
									"PICTURE_TYPE":     "playlist",
								},
							},
						},
					},
				},
			})
		case "albums":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"TAB": map[string]any{
						"albums": map[string]any{
							"data": []any{
								map[string]any{
									"ALB_ID":      "301",
									"ALB_TITLE":   "Discovery",
									"ALB_PICTURE": "deadbeef",
									"ART_ID":      "27",
									"ART_NAME":    "Daft Punk",
								},
							},
						},
					},
				},
			})
		case "artists":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"TAB": map[string]any{
						"artists": map[string]any{
							"data": []any{
								map[string]any{
									"ART_ID":      "27",
									"ART_NAME":    "Daft Punk",
									"ART_PICTURE": "cafe1234",
								},
							},
						},
					},
				},
			})
		case "history":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"TAB": map[string]any{
						"history": map[string]any{
							"data": []any{
								map[string]any{
									"SNG_ID":    "777",
									"SNG_TITLE": "Gateway History Song",
									"ART_ID":    "27",
									"ART_NAME":  "Daft Punk",
									"DURATION":  "180",
								},
							},
						},
					},
				},
			})
		}
	case "playlist.getSongs":
		pid, _ := body["playlist_id"].(string)
		start := int(body["start"].(float64))
		if pid == "99001" {
			all := []any{
				map[string]any{"SNG_ID": "101", "SNG_TITLE": "One More Time", "DURATION": "320", "ARTISTS": []any{map[string]any{"ART_ID": "27", "ART_NAME": "Daft Punk"}}},
				map[string]any{"SNG_ID": "102", "SNG_TITLE": "Aerodynamic", "DURATION": "212", "ARTISTS": []any{map[string]any{"ART_ID": "27", "ART_NAME": "Daft Punk"}}},
			}
			var slice []any
			if start < len(all) {
				slice = all[start:]
			}
			writeJSON(w, map[string]any{"error": []any{}, "results": map[string]any{"total": len(all), "data": slice}})
			return
		}
		var rows []any
		for _, sid := range f.playlistOrder {
			rows = append(rows, map[string]any{"SNG_ID": sid, "SNG_TITLE": "Song " + sid, "DURATION": "200"})
		}
		if start > len(rows) {
			start = len(rows)
		}
		writeJSON(w, map[string]any{"error": []any{}, "results": map[string]any{"total": len(rows), "data": rows[start:]}})
	case "deezer.pagePlaylist":
		pid, _ := body["playlist_id"].(string)
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"DATA": map[string]any{
					"PLAYLIST_ID":     pid,
					"TITLE":           "My Mix",
					"PARENT_USER_ID":  f.activeUserID,
					"PARENT_USERNAME": f.activeUserName,
					"NB_SONG":         2,
				},
				"SONGS": map[string]any{
					"total": 2,
					"data": []any{
						map[string]any{"SNG_ID": "11", "SNG_TITLE": "First", "DURATION": "180", "ALB_PICTURE": "abcd"},
						map[string]any{"SNG_ID": "22", "SNG_TITLE": "Second", "DURATION": "190"},
					},
				},
			},
		})
	case "deezer.pageSmartTracklist":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"DATA": map[string]any{
					"SMARTTRACKLIST_ID":    "daily-1",
					"AUTO_GENERATED_TITLE": "Daily Mix 1 - 31.10.2026",
					"NB_SONG":              1,
					"COVER":                map[string]any{"TYPE": "cover", "MD5": "abcd1234"},
				},
				"SONGS": map[string]any{
					"data": []any{
						map[string]any{"SNG_ID": "801", "SNG_TITLE": "Daily Song", "DURATION": "210"},
					},
				},
			},
		})
	case "favorite_song.add", "favorite_song.remove":
		f.likedActions = append(f.likedActions, method+":"+body["SNG_ID"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "album.addFavorite", "album.deleteFavorite":
		f.albumActions = append(f.albumActions, method+":"+body["ALB_ID"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "artist.addFavorite", "artist.deleteFavorite":
		f.artistActions = append(f.artistActions, method+":"+body["ART_ID"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.create":
		f.playlistActions = append(f.playlistActions, "create:"+body["title"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": "600"})
	case "playlist.update":
		f.playlistActions = append(f.playlistActions, "rename:"+body["playlist_id"].(string)+":"+body["title"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.delete":
		f.playlistActions = append(f.playlistActions, "delete:"+body["playlist_id"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.addSongs":
		f.playlistActions = append(f.playlistActions, "add:"+body["playlist_id"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.deleteSongs":
		f.playlistActions = append(f.playlistActions, "remove:"+body["playlist_id"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.updateOrder":
		rawOrder, _ := body["order"].([]any)
		var ord []string
		for _, v := range rawOrder {
			ord = append(ord, v.(string))
		}
		f.playlistOrder = ord
		f.playlistActions = append(f.playlistActions, "order:"+strings.Join(ord, ","))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.addFavorite":
		f.playlistActions = append(f.playlistActions, "save:"+body["parent_playlist_id"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "playlist.deleteFavorite":
		f.playlistActions = append(f.playlistActions, "unsave:"+body["playlist_id"].(string))
		writeJSON(w, map[string]any{"error": []any{}, "results": true})
	case "page.get":
		page, _ := body["PAGE"].(string)
		switch page {
		case "home":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"title": "Home",
					"sections": []any{
						map[string]any{
							"title": "Made for you",
							"items": []any{
								map[string]any{
									"type":     "flow",
									"id":       "chill",
									"title":    "Chill Flow",
									"pictures": []any{map[string]any{"type": "misc", "md5": "1122aabb"}},
									"data":     map[string]any{"id": "chill"},
								},
								map[string]any{
									"type": "smarttracklist",
									"data": map[string]any{
										"SMARTTRACKLIST_ID":    "daily-1",
										"AUTO_GENERATED_TITLE": "Daily Mix 1 - 01.05.2026",
										"NB_SONG":              20,
									},
								},
							},
						},
						map[string]any{
							"title":  "Genres",
							"target": "/channels/explore",
							"items": []any{
								map[string]any{
									"type":     "channel",
									"title":    "Rock",
									"target":   "/channels/rock",
									"pictures": []any{map[string]any{"type": "misc", "md5": "aabbccdd"}},
								},
							},
						},
						map[string]any{
							"title": "Podcasts",
							"items": []any{
								map[string]any{
									"type":              "channel",
									"title":             "Talk",
									"target":            "/channels/talk",
									"image_linked_item": map[string]any{"type": "talk", "md5": "0011"},
								},
							},
						},
					},
				},
			})
		case "channels/explore":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"title": "Explore",
					"sections": []any{
						map[string]any{
							"title": "Categories",
							"items": []any{
								map[string]any{"type": "channel", "title": "Rock", "target": "/channels/rock"},
								map[string]any{"type": "channel", "title": "Podcasts", "target": "/channels/podcasts"},
							},
						},
					},
				},
			})
		case "channels/rock":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"title": "Rock",
					"sections": []any{
						map[string]any{
							"title": "Top Rock Albums",
							"items": []any{
								map[string]any{"type": "album", "data": map[string]any{"ALB_ID": "400", "ALB_TITLE": "Nevermind", "ALB_PICTURE": "1234"}},
							},
						},
					},
				},
			})
		}
	case "album.getDiscography":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"data": []any{
					map[string]any{"ALB_ID": "302", "ALB_TITLE": "Featured Album", "ART_NAME": "Other Artist", "ALB_PICTURE": "aaaa"},
					map[string]any{"ALB_ID": "303", "ALB_TITLE": "Featured Album", "ART_NAME": "Other Artist", "ALB_PICTURE": "aaaa"}, // dup
				},
			},
		})
	case "search_getSuggestedQueries":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"SUGGESTION": []any{
					map[string]any{"QUERY": "daft punk"},
					map[string]any{"QUERY": "daft punk discovery"},
				},
			},
		})
	case "song.getLyrics":
		id, _ := body["sng_id"].(string)
		switch id {
		case "synced":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"LYRICS_WRITERS": "Guy-Manuel, Thomas Bangalter",
					"LYRICS_SYNC_JSON": []any{
						map[string]any{"milliseconds": "1200", "duration": "2500", "line": "One more time"},
						map[string]any{"lrc_timestamp": "[00:04.50]", "line": "We&#039;re gonna celebrate"},
					},
				},
			})
		case "unsynced":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"LYRICS_TEXT": "Plain line 1\nPlain line 2",
				},
			})
		default:
			writeJSON(w, map[string]any{
				"error":   map[string]any{"DATA_ERROR": "no lyrics"},
				"results": map[string]any{},
			})
		}
	case "radio.getUserRadio":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"data": []any{
					map[string]any{"SNG_ID": "901", "SNG_TITLE": "Flow Track 1", "DURATION": "200"},
					map[string]any{"SNG_ID": "902", "SNG_TITLE": "Flow Track 2", "DURATION": "210"},
				},
			},
		})
	case "song.getSearchTrackMix":
		writeJSON(w, map[string]any{
			"error": []any{},
			"results": map[string]any{
				"data": []any{
					map[string]any{"SNG_ID": "101", "SNG_TITLE": "Seed Track", "DURATION": "200"},
					map[string]any{"SNG_ID": "905", "SNG_TITLE": "Mix Track", "DURATION": "220"},
				},
			},
		})
	case "song.getListData":
		ids, _ := body["sng_ids"].([]any)
		sid := ids[0].(string)
		switch sid {
		case "fallback-track":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"data": []any{
						map[string]any{
							"SNG_ID": "fallback-track",
							"GAIN":   "-7.5",
							"FALLBACK": map[string]any{
								"SNG_ID":           "424242",
								"TRACK_TOKEN":      "tt-fallback",
								"FILESIZE_FLAC":    "15113",
								"FILESIZE_MP3_320": "8000",
								"FILESIZE_MP3_128": "4000",
							},
						},
					},
				},
			})
		case "-12345":
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"data": []any{
						map[string]any{
							"SNG_ID":            "-12345",
							"TRACK_TOKEN":       "tt-upload",
							"FILESIZE_MP3_MISC": "5000",
						},
					},
				},
			})
		default:
			writeJSON(w, map[string]any{
				"error": []any{},
				"results": map[string]any{
					"data": []any{
						map[string]any{
							"SNG_ID":           sid,
							"TRACK_TOKEN":      "tt-" + sid,
							"GAIN":             "-6.2",
							"FILESIZE_FLAC":    "20000",
							"FILESIZE_MP3_320": "10000",
							"FILESIZE_MP3_128": "5000",
						},
					},
				},
			})
		}
	default:
		http.Error(w, "unknown gateway method "+method, http.StatusBadRequest)
	}
}

func (f *fakeDeezer) handlePublic(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.quotaOnce {
		f.quotaOnce = false
		f.mu.Unlock()
		writeJSON(w, map[string]any{"error": map[string]any{"code": 4, "message": "Quota limit exceeded"}})
		return
	}
	f.mu.Unlock()

	path := strings.TrimPrefix(r.URL.Path, "/public")
	switch path {
	case "/search/track":
		writeJSON(w, map[string]any{
			"total": 2,
			"next":  f.srv.URL + "/public/search/track?index=1",
			"data": []any{
				map[string]any{
					"id":              101,
					"title":           "J&#039;ai Rêvé",
					"duration":        245,
					"explicit_lyrics": true,
					"artist":          map[string]any{"id": 27, "name": "Daft Punk"},
					"album":           map[string]any{"id": 301, "title": "Discovery", "md5_image": "deadbeef"},
				},
			},
		})
	case "/search/album":
		writeJSON(w, map[string]any{
			"total": 1,
			"data":  []any{map[string]any{"id": 301, "title": "Discovery", "md5_image": "deadbeef"}},
		})
	case "/search/artist":
		writeJSON(w, map[string]any{
			"total": 1,
			"data":  []any{map[string]any{"id": 27, "name": "Daft Punk", "picture_big": "https://cdn-images.dzcdn.net/images/artist/cafe1234/500x500-000000-80-0-0.jpg"}},
		})
	case "/search/playlist":
		writeJSON(w, map[string]any{
			"total": 1,
			"data":  []any{map[string]any{"id": 502, "title": "Curated", "nb_tracks": 10, "user": map[string]any{"id": 9999, "name": "Deezer"}}},
		})
	case "/search":
		writeJSON(w, map[string]any{
			"data": []any{
				map[string]any{"id": 101, "title": "Around the World", "duration": 420, "artist": map[string]any{"id": 27, "name": "Daft Punk"}},
			},
		})
	case "/album/301":
		writeJSON(w, map[string]any{
			"id":           301,
			"title":        "Discovery",
			"md5_image":    "deadbeef",
			"release_date": "2001-03-12",
			"artist":       map[string]any{"id": 27, "name": "Daft Punk"},
		})
	case "/album/301/tracks":
		writeJSON(w, map[string]any{
			"total": 2,
			"data": []any{
				map[string]any{"id": 101, "title": "One More Time", "duration": 320, "artist": map[string]any{"id": 27, "name": "Daft Punk"}},
				map[string]any{"id": 102, "title": "Aerodynamic", "duration": 212, "artist": map[string]any{"id": 27, "name": "Daft Punk"}},
			},
		})
	case "/artist/27":
		writeJSON(w, map[string]any{
			"id":         27,
			"name":       "Daft Punk",
			"picture_xl": "https://cdn-images.dzcdn.net/images/artist/cafe1234/1000x1000-000000-80-0-0.jpg",
		})
	case "/artist/27/top":
		writeJSON(w, map[string]any{
			"data": []any{
				map[string]any{"id": 101, "title": "One More Time", "duration": 320, "artist": map[string]any{"id": 27, "name": "Daft Punk"}},
			},
		})
	case "/artist/27/albums":
		writeJSON(w, map[string]any{
			"data": []any{
				map[string]any{"id": 301, "title": "Discovery", "md5_image": "deadbeef", "release_date": "2001-03-12"},
			},
		})
	case "/artist/27/radio":
		writeJSON(w, map[string]any{
			"data": []any{
				map[string]any{"id": 910, "title": "Artist Radio Song", "duration": 230, "artist": map[string]any{"id": 27, "name": "Daft Punk"}},
			},
		})
	default:
		writeJSON(w, map[string]any{"error": map[string]any{"code": 800, "message": "no data"}})
	}
}

func (f *fakeDeezer) handleMedia(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LicenseToken string `json:"license_token"`
		Media        []struct {
			Formats []struct {
				Cipher string `json:"cipher"`
				Format string `json:"format"`
			} `json:"formats"`
		} `json:"media"`
		TrackTokens []string `json:"track_tokens"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	fmtName := ""
	if len(body.Media) > 0 && len(body.Media[0].Formats) > 0 {
		fmtName = body.Media[0].Formats[0].Format
	}

	f.mu.Lock()
	f.lastMediaFmts = append(f.lastMediaFmts, fmtName)
	ok := f.licensedFormats[fmtName]
	f.cdnURLVersion++
	ver := f.cdnURLVersion
	f.mu.Unlock()

	if !ok {
		writeJSON(w, map[string]any{
			"data": []any{
				map[string]any{"errors": []any{map[string]any{"code": 2000, "message": "not licensed"}}},
			},
		})
		return
	}
	writeJSON(w, map[string]any{
		"data": []any{
			map[string]any{
				"media": []any{
					map[string]any{
						"format": fmtName,
						"sources": []any{
							map[string]any{"url": f.srv.URL + "/cdn/stream-" + fmtName + "?v=" + string(rune('0'+ver))},
						},
					},
				},
			},
		},
	})
}

func (f *fakeDeezer) handleCDN(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.cdnExpireOnce {
		f.cdnExpireOnce = false
		f.mu.Unlock()
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	plain := f.cdnPlain
	key := f.cdnTrackKey
	f.mu.Unlock()

	encrypted := encryptStriped(f.t, plain, key)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", stringInt(len(encrypted)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encrypted)
}

func stringInt(n int) string {
	return json.Number(string(bytes.TrimSpace([]byte(func() string {
		b, _ := json.Marshal(n)
		return string(b)
	}())))).String()
}

func TestParseARLAndSessionPersistence(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{testARL, testARL, true},
		{"arl=" + testARL, testARL, true},
		{"sid=xyz; arl=" + testARL + "; familyUserId=2", testARL, true},
		{`arl="` + strings.ToUpper(testARL) + `"`, strings.ToUpper(testARL), true},
		{"", "", false},
		{"shorthex1234", "", false},
		{"arl=not-hex-zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", "", false},
		{"sid=xyz; other=123", "", false},
	}
	for _, tc := range cases {
		got, err := parseARL(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("parseARL(%q) = (%q, %v), want (%q, ok=%v)", tc.in, got, err, tc.want, tc.ok)
		}
	}

	dir := t.TempDir()
	s, err := New(dir, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.relay.close()
	if err := s.SetSetting("arl", "sid=1; arl="+testARL); err != nil {
		t.Fatalf("SetSetting arl: %v", err)
	}
	if err := s.SetSetting("profile", "1002"); err != nil {
		t.Fatalf("SetSetting profile: %v", err)
	}
	s.Played(music.Track{ID: "55", Name: "Test Track"})

	if _, err := os.Stat(filepath.Join(dir, "session.json")); err != nil {
		t.Fatalf("session.json missing: %v", err)
	}

	s2, err := New(dir, nil)
	if err != nil {
		t.Fatalf("New reload: %v", err)
	}
	defer s2.relay.close()
	s2.c.gatewayURL = "http://127.0.0.1:1/never"
	if s2.Setting("arl") != testARL {
		t.Fatalf("reloaded arl = %q, want %q", s2.Setting("arl"), testARL)
	}
	if s2.Setting("profile") != "1002" {
		t.Fatalf("reloaded profile = %q, want 1002", s2.Setting("profile"))
	}
	recent, err := s2.Recent()
	if err != nil || len(recent) != 1 || recent[0].ID != "55" {
		t.Fatalf("reloaded recent = %+v, err=%v", recent, err)
	}
}

func TestStreamRequiresSignIn(t *testing.T) {
	f := newFakeDeezer(t)
	s := f.newSource(t.TempDir(), nil)
	if _, err := s.Stream("101", "lossless"); !errors.Is(err, music.ErrSignIn) {
		t.Fatalf("Stream signed out = %v, want ErrSignIn", err)
	}
}

func TestInfoAndCompliance(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.relay.close()

	info := s.Info()
	if info.ID != SourceID || info.Playback != music.PlaybackStream {
		t.Fatalf("unexpected Info: %+v", info)
	}
	if info.Download {
		t.Fatal("Info().Download MUST be false for strict DRM compliance")
	}
	if !s.Can("stream") || !s.Can("lyrics") || !s.Can("movePlaylistTrack") || !s.Can("followArtist") || s.Can("shows") || s.Can("comments") {
		t.Fatal("unexpected Can() capabilities")
	}
	if _, err := s.Shows(); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("Shows err = %v, want ErrUnsupported", err)
	}
	if _, err := s.Search("x", music.SearchShows, 0); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("SearchShows err = %v, want ErrUnsupported", err)
	}
}

func TestAuthFamilyAndTokenRefresh(t *testing.T) {
	f := newFakeDeezer(t)
	f.familyEnabled = true
	dir := t.TempDir()

	var signInCalled bool
	s := f.newSource(dir, func(url, cookiesOf string, until []string) (string, error) {
		signInCalled = true
		if len(until) != 1 || until[0] != "arl" {
			t.Errorf("unexpected until = %v", until)
		}
		return "arl=" + testARL + "; foo=bar", nil
	})

	acc, err := s.SignIn()
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	if !signInCalled || acc.ID != "1001" || acc.Name != "Alice" {
		t.Fatalf("SignIn account = %+v, called=%v", acc, signInCalled)
	}
	if !strings.Contains(acc.ImageURL, "{size}x{size}") {
		t.Fatalf("expected {size} template in avatar, got %q", acc.ImageURL)
	}

	// Family profiles exposed as select options in Info().Settings.
	var profSetting *music.Setting
	for _, st := range s.Info().Settings {
		if st.Key == "profile" {
			cp := st
			profSetting = &cp
		}
	}
	if profSetting == nil || profSetting.Type != "select" || len(profSetting.Options) != 2 {
		t.Fatalf("expected family profile select options, got %+v", profSetting)
	}

	// Switch to child profile.
	if err := s.SetSetting("profile", "1002"); err != nil {
		t.Fatalf("switch profile: %v", err)
	}
	acc, err = s.Account()
	if err != nil || acc == nil || acc.ID != "1002" || acc.Name != "Bob" {
		t.Fatalf("after switch Account = %+v, err=%v", acc, err)
	}

	// Expired checkForm token triggers automatic refresh + ARL rotation persists.
	f.expireTokenOnce = true
	f.rotateARLOnce = true
	if err := s.Like("101", true); err != nil {
		t.Fatalf("Like with expired token retry: %v", err)
	}
	if s.Setting("arl") != testRotatedARL {
		t.Fatalf("expected rotated ARL %q, got %q", testRotatedARL, s.Setting("arl"))
	}

	if err := s.SignOut(); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	acc, err = s.Account()
	if err != nil || acc != nil {
		t.Fatalf("after SignOut Account = (%+v, %v), want (nil, nil)", acc, err)
	}
}

func TestSearchSuggestAlbumArtist(t *testing.T) {
	f := newFakeDeezer(t)
	s := f.newSource(t.TempDir(), nil)
	_ = s.SetSetting("arl", testARL)
	if _, err := s.SignIn(); err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	// Trigger a quota error code 4 once to test automatic retry.
	f.quotaOnce = true
	res, err := s.Search("daft", music.SearchTracks, 0)
	if err != nil {
		t.Fatalf("SearchTracks: %v", err)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].Name != "J'ai Rêvé" || res.Tracks[0].Duration != 245000 || !res.Tracks[0].Explicit || !res.More {
		t.Fatalf("unexpected track search result: %+v", res)
	}

	for _, kind := range []music.SearchKind{music.SearchAlbums, music.SearchArtists, music.SearchPlaylists} {
		r, err := s.Search("daft", kind, 0)
		if err != nil || r.Len() != 1 {
			t.Fatalf("Search(%s) = (%+v, %v)", kind, r, err)
		}
	}

	sug, err := s.Suggest("daft")
	if err != nil || len(sug) != 2 || sug[0] != "daft punk" {
		t.Fatalf("Suggest = (%v, %v)", sug, err)
	}

	alb, err := s.Album("301")
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	if alb.Album.Name != "Discovery" || !alb.Album.Saved || len(alb.Tracks) != 2 || alb.Tracks[0].Album.Name != "Discovery" {
		t.Fatalf("unexpected AlbumPage: %+v", alb)
	}
	if !strings.Contains(alb.Album.ImageURL, "{size}x{size}") {
		t.Fatalf("expected {size} cover template, got %q", alb.Album.ImageURL)
	}

	art, err := s.Artist("27")
	if err != nil {
		t.Fatalf("Artist: %v", err)
	}
	if art.Artist.Name != "Daft Punk" || !art.Artist.Following || len(art.Tracks) != 1 || len(art.Albums) != 2 {
		t.Fatalf("unexpected ArtistPage: %+v", art)
	}
}

func TestPlaylistsLibraryHomeBrowseLyricsStations(t *testing.T) {
	f := newFakeDeezer(t)
	s := f.newSource(t.TempDir(), nil)
	_ = s.SetSetting("arl", testARL)
	if _, err := s.SignIn(); err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	// Playlists & Loved Tracks Fixed: true.
	pls, err := s.Playlists()
	if err != nil || len(pls) != 3 {
		t.Fatalf("Playlists = (%+v, %v)", pls, err)
	}
	if !pls[0].Fixed || !pls[0].Mine || pls[0].ID != "99001" {
		t.Fatalf("expected Loved Tracks fixed & mine, got %+v", pls[0])
	}
	if pls[1].Fixed || !pls[1].Mine || pls[2].Mine || !pls[2].Saved {
		t.Fatalf("unexpected playlist ownership flags: %+v", pls)
	}

	pl, err := s.Playlist("501")
	if err != nil || len(pl.Tracks) != 2 {
		t.Fatalf("Playlist(501) = (%+v, %v)", pl, err)
	}

	// Playlist CRUD + reorder + save.
	created, err := s.CreatePlaylist("Road Trip")
	if err != nil || created.ID != "600" || !created.Mine {
		t.Fatalf("CreatePlaylist = (%+v, %v)", created, err)
	}
	if err := s.RenamePlaylist("600", "Road Trip 2"); err != nil {
		t.Fatalf("RenamePlaylist: %v", err)
	}
	if err := s.AddToPlaylist("600", []string{"11", "22"}); err != nil {
		t.Fatalf("AddToPlaylist: %v", err)
	}
	if err := s.RemoveFromPlaylist("600", []string{"22"}); err != nil {
		t.Fatalf("RemoveFromPlaylist: %v", err)
	}
	if err := s.MovePlaylistTrack("501", 2, 0); err != nil {
		t.Fatalf("MovePlaylistTrack: %v", err)
	}
	if got := strings.Join(f.playlistOrder, ","); got != "33,11,22" {
		t.Fatalf("MovePlaylistTrack order = %s, want 33,11,22", got)
	}
	if err := s.SavePlaylist("502", true); err != nil {
		t.Fatalf("SavePlaylist(true): %v", err)
	}
	if err := s.SavePlaylist("502", false); err != nil {
		t.Fatalf("SavePlaylist(false): %v", err)
	}
	if err := s.DeletePlaylist("600"); err != nil {
		t.Fatalf("DeletePlaylist: %v", err)
	}

	// Liked, IsLiked, Like, SavedAlbums, SaveAlbum, FollowArtist.
	likedPage, err := s.Liked(0)
	if err != nil || len(likedPage.Tracks) != 2 {
		t.Fatalf("Liked = (%+v, %v)", likedPage, err)
	}
	likedMap, err := s.IsLiked([]string{"101", "999"})
	if err != nil || !likedMap["101"] || likedMap["999"] {
		t.Fatalf("IsLiked = (%+v, %v)", likedMap, err)
	}
	if err := s.Like("999", true); err != nil {
		t.Fatalf("Like: %v", err)
	}
	likedMap, _ = s.IsLiked([]string{"999"})
	if !likedMap["999"] {
		t.Fatal("expected IsLiked cache to reflect Like(999, true)")
	}
	savedAlbs, err := s.SavedAlbums(0)
	if err != nil || len(savedAlbs.Albums) != 1 || !savedAlbs.Albums[0].Saved {
		t.Fatalf("SavedAlbums = (%+v, %v)", savedAlbs, err)
	}
	if err := s.SaveAlbum("301", false); err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	if err := s.FollowArtist("27", false); err != nil {
		t.Fatalf("FollowArtist: %v", err)
	}

	// Recent merges local Played and gateway history.
	s.Played(music.Track{ID: "101", Name: "One More Time", Artists: []music.Artist{{ID: "27", Name: "Daft Punk"}}})
	recent, err := s.Recent()
	if err != nil || len(recent) != 2 || recent[0].ID != "101" || recent[1].ID != "777" {
		t.Fatalf("Recent = (%+v, %v)", recent, err)
	}

	// Home & Browse (podcast/talk sections excluded).
	home, err := s.Home()
	if err != nil || len(home.Sections) != 2 {
		t.Fatalf("Home = (%+v, %v)", home, err)
	}
	if len(home.Sections[0].Stations) != 1 || home.Sections[0].Stations[0].ID != "flow:chill" {
		t.Fatalf("expected Flow station on Home, got %+v", home.Sections[0])
	}
	if len(home.Sections[0].Playlists) != 1 || home.Sections[0].Playlists[0].Name != "Daily Mix 1" {
		t.Fatalf("expected undated smarttracklist on Home, got %+v", home.Sections[0].Playlists)
	}
	if home.Sections[1].MorePage != "channels/explore" {
		t.Fatalf("expected MorePage channels/explore, got %q", home.Sections[1].MorePage)
	}

	explore, err := s.Browse("channels/explore")
	if err != nil || len(explore.Sections) != 1 || len(explore.Sections[0].Links) != 1 || explore.Sections[0].Links[0].Page != "channels/rock" {
		t.Fatalf("Explore = (%+v, %v)", explore, err)
	}
	rock, err := s.Browse("channels/rock")
	if err != nil || rock.Title != "Rock" || len(rock.Sections) != 1 || len(rock.Sections[0].Albums) != 1 {
		t.Fatalf("Browse(channels/rock) = (%+v, %v)", rock, err)
	}
	smart, err := s.Browse("smarttracklist:daily-1")
	if err != nil || smart.Title != "Daily Mix 1" || len(smart.Sections[0].Tracks) != 1 {
		t.Fatalf("Browse(smarttracklist) = (%+v, %v)", smart, err)
	}

	// Lyrics: synced, unsynced LRC fallback, unavailable.
	lyr, err := s.Lyrics("synced")
	if err != nil || len(lyr.Lines) != 2 || lyr.Lines[0].Start != 1200 || lyr.Lines[0].End != 3700 ||
		lyr.Lines[1].Start != 4500 || lyr.Lines[1].Text != "We're gonna celebrate" || len(lyr.Writers) != 2 {
		t.Fatalf("synced Lyrics = (%+v, %v)", lyr, err)
	}
	unsynced, err := s.Lyrics("unsynced")
	if err != nil || unsynced.LRC != "Plain line 1\nPlain line 2" {
		t.Fatalf("unsynced Lyrics = (%+v, %v)", unsynced, err)
	}
	if _, err := s.Lyrics("missing"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("missing Lyrics err = %v, want ErrUnavailable", err)
	}

	// Stations & SongRadio.
	stations, err := s.Stations()
	if err != nil || len(stations) < 2 || stations[0].ID != "flow:default" {
		t.Fatalf("Stations = (%+v, %v)", stations, err)
	}
	if st, ok := s.SongStation(music.Track{ID: "101", Name: "One More Time"}); !ok || st.ID != "track:101" {
		t.Fatalf("SongStation = (%+v, %v)", st, ok)
	}
	if _, ok := s.SongStation(music.Track{ID: "-5", Name: "Upload"}); ok {
		t.Fatal("SongStation should reject negative user upload IDs")
	}
	flowTracks, err := s.StationNext("flow:default")
	if err != nil || len(flowTracks) != 2 {
		t.Fatalf("StationNext(flow) = (%+v, %v)", flowTracks, err)
	}
	mixTracks, err := s.StationNext("track:101")
	if err != nil || len(mixTracks) != 1 || mixTracks[0].ID != "905" {
		t.Fatalf("StationNext(track:101) = (%+v, %v)", mixTracks, err)
	}
	artTracks, err := s.StationNext("artist:27")
	if err != nil || len(artTracks) != 1 || artTracks[0].ID != "910" {
		t.Fatalf("StationNext(artist:27) = (%+v, %v)", artTracks, err)
	}
}

func TestEndToEndDecryptedStreaming(t *testing.T) {
	f := newFakeDeezer(t)
	s := f.newSource(t.TempDir(), nil)
	_ = s.SetSetting("arl", testARL)
	if _, err := s.SignIn(); err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	// Prepare plaintext audio (7 full blocks + 777 tail bytes) encrypted with
	// the FALLBACK track's effective ID ("424242").
	plain := make([]byte, 7*blockSize+777)
	for i := range plain {
		plain[i] = byte((i*17 + 42) & 0xff)
	}
	f.cdnPlain = plain
	f.cdnTrackKey = deriveTrackKey("424242", fallbackSecret)
	f.cdnExpireOnce = true // also verify automatic renewal on upstream 403

	st, err := s.Stream("fallback-track", "lossless")
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if !st.Confidential {
		t.Fatal("Stream.Confidential MUST be true")
	}
	if st.Type != "flac" || st.Quality != "lossless" || st.BitRate != 1411 || st.Size != 15113 || st.Gain != -7.5 {
		t.Fatalf("unexpected stream metadata: %+v", st)
	}
	if !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("expected loopback URL, got %q", st.URL)
	}
	if st.Headers[streamAuthHeader] == "" {
		t.Fatal("expected per-stream auth header on Stream.Headers")
	}

	// Unauthorized loopback requests MUST be rejected with 403.
	resNoAuth, err := http.Get(st.URL)
	if err != nil {
		t.Fatalf("GET without auth: %v", err)
	}
	resNoAuth.Body.Close()
	if resNoAuth.StatusCode != http.StatusForbidden {
		t.Fatalf("GET without auth status = %d, want 403", resNoAuth.StatusCode)
	}

	reqBad, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	reqBad.Header.Set(streamAuthHeader, "wrong-token")
	resBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatalf("GET with wrong auth: %v", err)
	}
	resBad.Body.Close()
	if resBad.StatusCode != http.StatusForbidden {
		t.Fatalf("GET with wrong auth status = %d, want 403", resBad.StatusCode)
	}

	// Authorized HEAD returns 200 OK with exact Content-Length.
	reqHead, _ := http.NewRequest(http.MethodHead, st.URL, nil)
	reqHead.Header.Set(streamAuthHeader, st.Headers[streamAuthHeader])
	resHead, err := http.DefaultClient.Do(reqHead)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	resHead.Body.Close()
	if resHead.StatusCode != http.StatusOK || resHead.Header.Get("Content-Type") != "audio/flac" || resHead.ContentLength != int64(len(plain)) {
		t.Fatalf("HEAD status=%d type=%q len=%d", resHead.StatusCode, resHead.Header.Get("Content-Type"), resHead.ContentLength)
	}

	// Authorized GET returns exact decrypted plaintext bytes.
	reqOK, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	reqOK.Header.Set(streamAuthHeader, st.Headers[streamAuthHeader])
	resOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("GET with auth: %v", err)
	}
	got, err := io.ReadAll(resOK.Body)
	resOK.Body.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if resOK.StatusCode != http.StatusOK || resOK.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("GET status=%d cache-control=%q", resOK.StatusCode, resOK.Header.Get("Cache-Control"))
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted stream mismatch (got %d bytes, want %d)", len(got), len(plain))
	}

	// Plan entitlement enforcement: HQ-only plan requesting lossless clamps to MP3_320.
	f.mu.Lock()
	f.planLossless = false
	f.planHQ = true
	f.lastMediaFmts = nil
	f.mu.Unlock()
	if err := s.c.refresh(); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	stHQ, err := s.Stream("101", "lossless")
	if err != nil {
		t.Fatalf("Stream HQ plan: %v", err)
	}
	if !stHQ.Confidential || stHQ.Type != "mp3" || stHQ.Quality != "high" || stHQ.BitRate != 320 {
		t.Fatalf("unexpected HQ stream: %+v", stHQ)
	}
	if len(f.lastMediaFmts) != 1 || f.lastMediaFmts[0] != "MP3_320" {
		t.Fatalf("expected HQ plan to request only MP3_320, got %v", f.lastMediaFmts)
	}

	// Standard-only plan requesting lossless clamps to MP3_128.
	f.mu.Lock()
	f.planLossless = false
	f.planHQ = false
	f.lastMediaFmts = nil
	f.mu.Unlock()
	if err := s.c.refresh(); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	stStd, err := s.Stream("101", "lossless")
	if err != nil {
		t.Fatalf("Stream std plan: %v", err)
	}
	if !stStd.Confidential || stStd.Type != "mp3" || stStd.Quality != "standard" || stStd.BitRate != 128 {
		t.Fatalf("unexpected standard stream: %+v", stStd)
	}

	// User upload (negative track ID) uses MP3_MISC.
	f.mu.Lock()
	f.lastMediaFmts = nil
	f.mu.Unlock()
	stUp, err := s.Stream("-12345", "lossless")
	if err != nil {
		t.Fatalf("Stream user upload: %v", err)
	}
	if !stUp.Confidential || stUp.Type != "mp3" || len(f.lastMediaFmts) != 1 || f.lastMediaFmts[0] != "MP3_MISC" {
		t.Fatalf("unexpected upload stream: %+v, fmts=%v", stUp, f.lastMediaFmts)
	}
}

func TestTrackSetsSourceID(t *testing.T) {
	tr, ok := parseTrack(rawObj{"id": float64(101), "title": "Track"})
	if !ok || tr.Source != SourceID {
		t.Fatalf("parseTrack = (%+v, %v), want Source=%q", tr, ok, SourceID)
	}
}
