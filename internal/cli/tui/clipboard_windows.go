//go:build windows

package tui

import (
	"fmt"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	getClipboardData = user32.NewProc("GetClipboardData")
	globalLock       = kernel32.NewProc("GlobalLock")
	globalUnlock     = kernel32.NewProc("GlobalUnlock")
	globalSize       = kernel32.NewProc("GlobalSize")
	rtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")
)

func clipboardText() (string, error) {
	opened := false
	for range 5 {
		if ok, _, _ := openClipboard.Call(0); ok != 0 {
			opened = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !opened {
		return "", fmt.Errorf("clipboard unavailable")
	}
	defer closeClipboard.Call()
	h, _, _ := getClipboardData.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return "", fmt.Errorf("clipboard has no text")
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("clipboard unavailable")
	}
	defer globalUnlock.Call(h)
	size, _, _ := globalSize.Call(h)
	if size < 2 || size > 2*1024*1024 {
		return "", fmt.Errorf("clipboard text is too large")
	}
	words := make([]uint16, int(size/2))
	rtlMoveMemory.Call(uintptr(unsafe.Pointer(&words[0])), p, uintptr(len(words)*2))
	for i, word := range words {
		if word == 0 {
			return string(utf16.Decode(words[:i])), nil
		}
	}
	return string(utf16.Decode(words)), nil
}
