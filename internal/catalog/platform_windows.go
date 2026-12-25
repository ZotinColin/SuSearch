package catalog

import (
	"context"
	"encoding/binary"
	"math"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the parser subprocess joins this job. A host may disallow nested jobs,
// in which case RunWorker still enforces its Go heap target.
func limitWorker() {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	// No KILL_ON_JOB_CLOSE flag: the limit remains until this process exits.
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	limits.ProcessMemoryLimit = workerLimit << 20
	ok, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	runtime.KeepAlive(&limits)
	if err == nil && ok != 0 {
		windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	}
}

var (
	statsKernel   = windows.NewLazySystemDLL("kernel32.dll")
	memoryStatus  = statsKernel.NewProc("GlobalMemoryStatusEx")
	processMemory = statsKernel.NewProc("K32GetProcessMemoryInfo")
)

// Win32 MEMORYSTATUSEX and PROCESS_MEMORY_COUNTERS have different field widths.
type winMemoryStatus struct {
	size, load                                                              uint32
	totalPhysical, availablePhysical                                        uint64
	pageFile, availablePageFile, virtual, availableVirtual, extendedVirtual uint64
}
type winProcessCounters struct {
	size, faults                                                     uint32
	peakWorkingSet, workingSet                                       uintptr
	peakPaged, paged, peakNonPaged, nonPaged, pageFile, peakPageFile uintptr
}

func statsMiB(n uint64) float64 { return math.Round(float64(n)*100/(1<<20)) / 100 }

func platformStats(m map[string]any, dir string, pid int) {
	for _, key := range []string{"rss_mib", "peak_rss_mib", "worker_rss_mib", "worker_peak_rss_mib", "available_mib", "disk_free_mib"} {
		m[key] = nil
	}
	var status winMemoryStatus
	status.size = uint32(unsafe.Sizeof(status))
	if ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&status))); ok != 0 {
		m["available_mib"] = statsMiB(status.availablePhysical)
	}
	if path, err := windows.UTF16PtrFromString(dir); err == nil {
		var available uint64
		if windows.GetDiskFreeSpaceEx(path, &available, nil, nil) == nil {
			m["disk_free_mib"] = statsMiB(available)
		}
	}
	capture := func(h windows.Handle, prefix string) {
		var stats winProcessCounters
		stats.size = uint32(unsafe.Sizeof(stats))
		if ok, _, _ := processMemory.Call(uintptr(h), uintptr(unsafe.Pointer(&stats)), uintptr(stats.size)); ok != 0 {
			m[prefix+"rss_mib"] = statsMiB(uint64(stats.workingSet))
			m[prefix+"peak_rss_mib"] = statsMiB(uint64(stats.peakWorkingSet))
		}
	}
	capture(windows.CurrentProcess(), "")
	if pid > 0 {
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid)); err == nil {
			defer windows.CloseHandle(h)
			capture(h, "worker_")
		}
	}
}

func watch(ctx context.Context, root string, notify func(string), markFull func()) {
	root, err := filepath.Abs(root)
	if err != nil {
		return
	}
	path, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	const flags = windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OVERLAPPED
	h, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return
	}
	defer windows.CloseHandle(event)

	// Keep the asynchronous buffers at stable addresses until I/O completes.
	// 64 KiB is also the maximum buffer for an SMB directory handle.
	buf := make([]byte, 64<<10)
	var ov windows.Overlapped
	var pins runtime.Pinner
	pins.Pin(&buf[0])
	pins.Pin(&ov)
	defer pins.Unpin()
	const changes = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	for ctx.Err() == nil {
		ov = windows.Overlapped{HEvent: event}
		if windows.ResetEvent(event) != nil {
			return
		}
		err = windows.ReadDirectoryChanges(h, &buf[0], uint32(len(buf)), true, changes, nil, &ov, 0)
		var n uint32
		if err == nil || err == windows.ERROR_IO_PENDING {
			// Register cancellation after submission. Even when cancellation
			// races completion, drain both before reusing ov or closing h.
			canceled := make(chan struct{})
			stop := context.AfterFunc(ctx, func() {
				windows.CancelIoEx(h, &ov)
				close(canceled)
			})
			err = windows.GetOverlappedResult(h, &ov, &n, true)
			if !stop() {
				<-canceled
			}
		}
		if ctx.Err() != nil {
			return
		}
		if err == windows.ERROR_NOTIFY_ENUM_DIR || err == windows.ERROR_MORE_DATA {
			markFull()
			continue
		}
		if err != nil {
			return
		}
		if n == 0 || n > uint32(len(buf)) || !notifyDirectory(root, buf[:n], notify) {
			markFull()
		}
	}
}

// FILE_NOTIFY_INFORMATION uses byte offsets and non-NUL-terminated UTF-16.
// Forward both sides of renames so the old index entry can be removed.
func notifyDirectory(root string, buf []byte, notify func(string)) bool {
	for len(buf) >= 14 {
		next := int(binary.LittleEndian.Uint32(buf))
		size := int(binary.LittleEndian.Uint32(buf[8:]))
		if size < 2 || size%2 != 0 || size > len(buf)-12 {
			return false
		}
		name := windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[12])), size/2))
		notify(filepath.Join(root, name))
		if next == 0 {
			return true
		}
		if next < 12+size || next > len(buf) || next%4 != 0 {
			return false
		}
		buf = buf[next:]
	}
	return false
}
