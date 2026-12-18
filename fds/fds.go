// Package fds for detecting and enumerating valid file descriptors.
//
// Part of mostly package (https://github.com/aerth/mostly)
package fds

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"sync"
	"syscall"

	"github.com/aerth/mostly/stackerr"
)

var (
	mu      sync.Mutex
	m       [1024]*os.File
	checked [1024]bool
	stats   [1024]os.FileInfo
)

var (
	DefaultWriter = io.Discard    // for [Reader]
	DefaultReader = &noopReader{} // for [Writer]
	DefaultLimit  = 12            //255           // for [List]
)

type noopReader struct{}

func (*noopReader) Read(p []byte) (n int, err error) {
	return 0, io.EOF
}

var Errorf = stackerr.Errorf

// CloseAll does not attempt opening.
func CloseAll() error {
	var errs error
	var m2 [1024]*os.File
	mu.Lock()
	m2, m = m, m2
	mu.Unlock() // OK
	if len(m2) == 0 {
		return nil
	}
	for fd, f := range m2[3:] {
		err := f.Close()
		errs = errors.Join(errs, Errorf("closing fd-%d: %w", fd, err))
	}
	return errs
}

// Close does not attempt opening
func Close(fd int) error {
	var f *os.File
	var cached bool
	mu.Lock()
	defer mu.Unlock()
	f = m[uintptr(fd)]
	m[uintptr(fd)] = nil
	if !cached {
		return nil
	}
	return f.Close()
}

// Reader returns *os.File fd, or DefaultReader which always returns EOF
//
// may want to check if readable first.
func Reader(fd int) io.Reader {
	f, ok := Get(fd)
	if !ok {
		return DefaultReader
	}
	return f
}

// Writer returns *os.File fd, or DefaultWriter which discards all
//
// may want to check if writable first.
func Writer(fd int) io.Writer {
	f, ok := Get(fd)
	if !ok {
		return DefaultWriter
	}
	return f
}

// Writable may return false negative
func Writable[T ~uintptr | ~int | ~uint](fd T) bool {
	st := Stat(fd)
	return st != nil && st.Mode().Perm()&0x010 != 0
}

func Stat[T ~uintptr | ~int | ~uint](fd T) os.FileInfo {
	_, st, ok := get(fd)
	if !ok {
		return nil
	}
	return st
}

// Readable may return false negative
func Readable[T ~uintptr | ~int | ~uint](fd T) bool {
	st := Stat(fd)
	return st != nil && st.Mode().Perm()&0x010 == 0
}

// List default amount
func List() []uintptr {
	return ListN(DefaultLimit)
}

// ListN amount scans
func ListN(n int) []uintptr {
	var fds []uintptr
	for i := range n {
		_, ok := Get(i)
		if ok {
			fds = append(fds, uintptr(i))
		}
	}
	return fds
}

// Get file by number
func Get[T ~uintptr | ~int | ~uint](fd T) (*os.File, bool) {
	f, _, ok := get(fd)
	return f, ok
}

func get[T ~uintptr | ~int | ~uint](fd T) (*os.File, os.FileInfo, bool) {
	var f *os.File
	var cached bool
	mu.Lock()
	defer mu.Unlock()
	f = m[uintptr(fd)]
	cached = checked[uintptr(fd)]
	if cached {
		return f, stats[uintptr(fd)], f != nil
	}
	checked[uintptr(fd)] = true
	f = os.NewFile(uintptr(fd), fmt.Sprintf("fd-%d", fd))
	if f == nil {
		return nil, nil, false // havent seen this
	}
	st, err := f.Stat()
	if err != nil {
		if !strings.Contains(err.Error(), "bad file descriptor") {
			slog.Error(fmt.Sprintf("Error: %T %#v", err, err), "err", err)
		}
		// required to close or else future (e.g. network connections) writes will fail with: "bad file descriptor"
		if err := f.Close(); err != nil {
			if e, ok := errors.AsType[*fs.PathError](err); ok {
				err = e.Err
			}
			if e, ok := errors.AsType[syscall.Errno](err); ok {
				if e == 9 {
					return nil, nil, false // ignore printing usual error, TODO: other OS
				}
			}
			slog.Error("close", "fd", fd, "err", err, "typ", fmt.Sprintf("%T", err))
		}
		return nil, nil, false
	}
	stats[uintptr(fd)] = st
	m[uintptr(fd)] = f
	return f, st, f != nil
}
