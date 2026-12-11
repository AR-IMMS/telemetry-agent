//go:build windows

package agentinstallation

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	windowsEnvRegistryPath = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	hwndBroadcast          = 0xffff
	wmSettingChange        = 0x001a
	smtoAbortIfHung        = 0x0002
)

var (
	user32DLL           = windows.NewLazySystemDLL("user32.dll")
	procSendMsgTimeoutW = user32DLL.NewProc("SendMessageTimeoutW")
)

type windowsPathRegistrar struct{}

func defaultPathRegistrar() PathRegistrar {
	return windowsPathRegistrar{}
}

func (windowsPathRegistrar) EnsureOnPath(layout Layout) error {
	dir := strings.TrimSpace(layout.InstallDirectory)
	if dir == "" {
		return nil
	}
	return mutateWindowsMachinePath(func(current string) (string, bool) {
		return AppendPathEntry(current, dir, ';', true)
	})
}

func (windowsPathRegistrar) RemoveFromPath(installDir string) error {
	dir := strings.TrimSpace(installDir)
	if dir == "" {
		return nil
	}
	return mutateWindowsMachinePath(func(current string) (string, bool) {
		return RemovePathEntry(current, dir, ';', true)
	})
}

func mutateWindowsMachinePath(mutate func(current string) (string, bool)) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, windowsEnvRegistryPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Windows system Environment registry key: %w", err)
	}
	defer key.Close()

	current, valType, err := key.GetStringValue("Path")
	if err != nil && err != registry.ErrNotExist {
		return fmt.Errorf("read Windows system Path: %w", err)
	}
	updated, changed := mutate(current)
	if !changed {
		return nil
	}
	if valType == registry.EXPAND_SZ || strings.Contains(updated, "%") {
		if err := key.SetExpandStringValue("Path", updated); err != nil {
			return fmt.Errorf("write Windows system Path (EXPAND_SZ): %w", err)
		}
	} else {
		if err := key.SetStringValue("Path", updated); err != nil {
			return fmt.Errorf("write Windows system Path: %w", err)
		}
	}
	broadcastWindowsEnvironmentChange()
	return nil
}

func broadcastWindowsEnvironmentChange() {
	envPtr, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMsgTimeoutW.Call(
		uintptr(hwndBroadcast),
		uintptr(wmSettingChange),
		0,
		uintptr(unsafe.Pointer(envPtr)),
		uintptr(smtoAbortIfHung),
		uintptr(5000),
		uintptr(unsafe.Pointer(&result)),
	)
}
