package voip

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// v4l2Capability is struct v4l2_capability of linux/videodev2.h.
type v4l2Capability struct {
	driver     [16]byte
	card       [32]byte
	busInfo    [32]byte
	version    uint32
	driverCaps uint32
	nodeCaps   uint32
	reserved   [3]uint32
}

// vidiocQueryCap is VIDIOC_QUERYCAP: _IOR('V', 0, struct v4l2_capability).
const vidiocQueryCap = 2<<30 | unsafe.Sizeof(v4l2Capability{})<<16 | 'V'<<8

// queryV4L2 asks a video node what it can do. That starts no stream.
func queryV4L2(node string) (v4l2Caps, error) {
	fd, err := unix.Open(node, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: node, Err: err}
	}
	defer unix.Close(fd)
	var c v4l2Capability
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), vidiocQueryCap, uintptr(unsafe.Pointer(&c))); errno != 0 {
		return 0, errno
	}
	return nodeCaps(c.driverCaps, c.nodeCaps), nil
}
