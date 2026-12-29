//go:build linux

package discovery

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func scanListeningSockets(ctx context.Context) []ListeningSocket {
	inodeToProc := mapSocketInodesToProcesses(ctx)
	var sockets []ListeningSocket
	seen := make(map[string]struct{})
	for _, procFile := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		if ctx != nil && ctx.Err() != nil {
			return sockets
		}
		parsed := parseProcNetTCP(procFile, inodeToProc)
		for _, s := range parsed {
			key := fmt.Sprintf("%d:%d:%s", s.Port, s.PID, s.ProcessName)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			sockets = append(sockets, s)
		}
	}
	return sockets
}

type socketOwner struct {
	pid  int
	name string
}

func mapSocketInodesToProcesses(ctx context.Context) map[string]socketOwner {
	owners := make(map[string]socketOwner)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return owners
	}
	for _, entry := range entries {
		if ctx != nil && ctx.Err() != nil {
			return owners
		}
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		fdDir := filepath.Join("/proc", entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var procName string
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
			if inode == "" {
				continue
			}
			if procName == "" {
				if comm, commErr := os.ReadFile(filepath.Join("/proc", entry.Name(), "comm")); commErr == nil {
					procName = strings.TrimSpace(string(comm))
				}
			}
			owners[inode] = socketOwner{pid: pid, name: procName}
		}
	}
	return owners
}

func parseProcNetTCP(path string, owners map[string]socketOwner) []ListeningSocket {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []ListeningSocket
	scanner := bufio.NewScanner(f)
	// Skip header line.
	if !scanner.Scan() {
		return nil
	}
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		// State 0A == TCP_LISTEN.
		if fields[3] != "0A" {
			continue
		}
		localAddr := fields[1]
		idx := strings.LastIndex(localAddr, ":")
		if idx <= 0 {
			continue
		}
		port64, err := strconv.ParseInt(localAddr[idx+1:], 16, 32)
		if err != nil || port64 <= 0 || port64 > 65535 {
			continue
		}
		inode := fields[9]
		owner := owners[inode]
		out = append(out, ListeningSocket{
			Port:        int(port64),
			PID:         owner.pid,
			ProcessName: owner.name,
			Addr:        localAddr,
		})
	}
	return out
}
