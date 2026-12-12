// N7: four ways for the app to read the core's streams across the FFI, on made-up streams.
// Each frame starts with the time it was made (CLOCK_MONOTONIC, ns), so the app can tell how late it got it.
package main

/*
#include <stdlib.h>
#include <string.h>
#include <time.h>
typedef void (*frame_cb)(int id, void *data, int len);
static inline void call_cb(frame_cb f, int id, void *data, int len) { f(id, data, len); }
static inline long long mono_ns(void) { struct timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts); return (long long)ts.tv_sec * 1000000000LL + ts.tv_nsec; }
*/
import "C"

import (
	"encoding/binary"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

type stream struct {
	frames chan []byte
	stop   chan struct{}
}

var (
	mu      sync.Mutex
	streams = map[int]*stream{}
	any     = make(chan anyFrame, 1024)
	cb      C.frame_cb
)

type anyFrame struct {
	id int
	b  []byte
}

//export LabSetCallback
func LabSetCallback(f C.frame_cb) { cb = f }

// LabStart starts n streams of perSec frames of size bytes each. mode: 0 a queue per stream (LabNext, LabTryNext),
// 1 the callback, 2 one queue for all (LabNextAny).
//
//export LabStart
func LabStart(n, perSec, size, mode C.int) {
	mu.Lock()
	defer mu.Unlock()
	for drained := false; !drained; { // a wake-up frame left by the last LabStop
		select {
		case <-any:
		default:
			drained = true
		}
	}
	for id := 0; id < int(n); id++ {
		s := &stream{frames: make(chan []byte, 32), stop: make(chan struct{})}
		streams[id] = s
		go func(id int, s *stream) {
			defer close(s.frames)
			tick := time.NewTicker(time.Second / time.Duration(perSec))
			defer tick.Stop()
			time.Sleep(time.Duration(id) * time.Millisecond) // not all at one instant
			for {
				select {
				case <-s.stop:
					return
				case <-tick.C:
				}
				b := make([]byte, size)
				binary.LittleEndian.PutUint64(b, uint64(C.mono_ns()))
				switch mode {
				case 1:
					p := C.CBytes(b)
					C.call_cb(cb, C.int(id), p, C.int(len(b)))
					C.free(p)
				case 2:
					select {
					case any <- anyFrame{id, b}:
					case <-s.stop:
						return
					}
				default:
					select {
					case s.frames <- b:
					case <-s.stop:
						return
					}
				}
			}
		}(id, s)
	}
}

func get(id C.int) *stream {
	mu.Lock()
	defer mu.Unlock()
	return streams[int(id)]
}

// LabNext blocks for the stream's next frame: its length, copied to out (cap bytes); 0 at its end.
//
//export LabNext
func LabNext(id C.int, out unsafe.Pointer, cap C.int) C.int {
	s := get(id)
	if s == nil {
		return 0
	}
	b, ok := <-s.frames
	if !ok {
		return 0
	}
	C.memcpy(out, unsafe.Pointer(&b[0]), C.size_t(min(len(b), int(cap))))
	return C.int(len(b))
}

// LabTryNext is LabNext that does not wait: -1 when there is no frame yet.
//
//export LabTryNext
func LabTryNext(id C.int, out unsafe.Pointer, cap C.int) C.int {
	s := get(id)
	if s == nil {
		return 0
	}
	select {
	case b, ok := <-s.frames:
		if !ok {
			return 0
		}
		C.memcpy(out, unsafe.Pointer(&b[0]), C.size_t(min(len(b), int(cap))))
		return C.int(len(b))
	default:
		return -1
	}
}

// LabNextAny blocks for the next frame of any stream; 0 after LabStop.
//
//export LabNextAny
func LabNextAny(id *C.int, out unsafe.Pointer, cap C.int) C.int {
	f, ok := <-any
	if !ok || f.b == nil {
		return 0
	}
	*id = C.int(f.id)
	C.memcpy(out, unsafe.Pointer(&f.b[0]), C.size_t(min(len(f.b), int(cap))))
	return C.int(len(f.b))
}

//export LabStop
func LabStop() {
	mu.Lock()
	for id, s := range streams {
		close(s.stop)
		delete(streams, id)
	}
	mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	select {
	case any <- anyFrame{}: // wakes a LabNextAny reader
	default:
	}
}

//export LabGoroutines
func LabGoroutines() C.int { return C.int(runtime.NumGoroutine()) }

func main() {}
