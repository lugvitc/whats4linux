// Package memtrim gives freed C heap memory back to the kernel.
//
// Decoded pictures live in C memory (GdkMemoryTexture over g_bytes_new
// copies, libjpeg's work buffers, Cairo surfaces). glibc's malloc keeps
// what is freed: it raises its mmap threshold to the size of every large
// mmapped block freed (up to 32 MiB), so later pixel buffers are carved
// out of the brk heap and the arenas, and their pages stay resident after
// the pictures scroll away. This package pins the threshold (Configure)
// and trims the heap after a burst of drops (Trimmer). Both are no-ops on
// other C libraries (musl has neither mallopt's M_MMAP_THRESHOLD nor
// malloc_trim).
package memtrim

// #include <stdlib.h>
// #include <stddef.h>
// #ifdef __GLIBC__
// #include <malloc.h>
// #endif
//
// typedef struct {
// 	size_t arena, ordblks, hblks, hblkhd, uordblks, fordblks, keepcost;
// } w4l_mallinfo;
//
// static int w4l_glibc(void) {
// #ifdef __GLIBC__
// 	return 1;
// #else
// 	return 0;
// #endif
// }
//
// #if defined(__GLIBC__) && (__GLIBC__ > 2 || (__GLIBC__ == 2 && __GLIBC_MINOR__ >= 33))
// #define W4L_MALLINFO2 1
// #else
// #define W4L_MALLINFO2 0
// #endif
//
// static int w4l_mallinfo2_supported(void) { return W4L_MALLINFO2; }
//
// static int w4l_mallinfo2(w4l_mallinfo *out) {
// #if W4L_MALLINFO2
// 	struct mallinfo2 m = mallinfo2();
// 	out->arena = m.arena;
// 	out->ordblks = m.ordblks;
// 	out->hblks = m.hblks;
// 	out->hblkhd = m.hblkhd;
// 	out->uordblks = m.uordblks;
// 	out->fordblks = m.fordblks;
// 	out->keepcost = m.keepcost;
// 	return 1;
// #else
// 	(void)out;
// 	return 0;
// #endif
// }
//
// static int w4l_malloc_trim(void) {
// #ifdef __GLIBC__
// 	return malloc_trim(0);
// #else
// 	return 0;
// #endif
// }
//
// static int w4l_mmap_threshold(int n) {
// #ifdef __GLIBC__
// 	return mallopt(M_MMAP_THRESHOLD, n);
// #else
// 	(void)n;
// 	return 0;
// #endif
// }
import "C"

import "strconv"

// Glibc reports whether the program is linked against glibc (the only C
// library whose malloc this package tunes).
var Glibc = C.w4l_glibc() != 0

// MallinfoSupported reports whether Stats works: glibc 2.33 or later
// (mallinfo2), as built against.
var MallinfoSupported = C.w4l_mallinfo2_supported() != 0

// MallocInfo is glibc's mallinfo2: totals over all arenas, in bytes.
type MallocInfo struct {
	Arena    int64 // non-mmapped space taken from the system (brk heap + arena heaps)
	Chunks   int64 // free chunks
	MmapN    int64 // mmapped blocks
	Mmapped  int64 // bytes in mmapped blocks
	InUse    int64 // allocated non-mmapped bytes
	Free     int64 // free non-mmapped bytes (held, not returned)
	Trimable int64 // releasable top of the main heap
}

// Stats returns glibc's malloc totals; ok is false when not
// MallinfoSupported (other C libraries, glibc before 2.33). It takes every arena's lock: for diagnostics,
// not hot paths.
func Stats() (info MallocInfo, ok bool) {
	var m C.w4l_mallinfo
	if C.w4l_mallinfo2(&m) == 0 {
		return MallocInfo{}, false
	}
	return MallocInfo{
		Arena: int64(m.arena), Chunks: int64(m.ordblks), MmapN: int64(m.hblks), Mmapped: int64(m.hblkhd),
		InUse: int64(m.uordblks), Free: int64(m.fordblks), Trimable: int64(m.keepcost),
	}, true
}

// Trim runs malloc_trim(0): every arena's free pages go back to the
// kernel (madvise), not only the heap top. It reports whether memory was
// released (always false off glibc). Thread safe; it holds each arena's
// lock while it walks it, so run it off latency-sensitive threads.
func Trim() bool { return C.w4l_malloc_trim() != 0 }

// SetMmapThreshold pins glibc's mmap threshold to n bytes: blocks of at
// least n are mmapped and unmapped on free. Pinning also turns off the
// dynamic threshold. It reports whether glibc accepted n (glibc refuses
// values above maxMmapThreshold; always false off glibc).
func SetMmapThreshold(n int) bool {
	if n < 0 || n > maxMmapThreshold {
		return false
	}
	return C.w4l_mmap_threshold(C.int(n)) != 0
}

// maxMmapThreshold is glibc's DEFAULT_MMAP_THRESHOLD_MAX, 4 MiB per byte
// of a long: 32 MiB on 64-bit, 16 MiB on 32-bit (Linux longs are word
// sized, like Go's int).
const maxMmapThreshold = 4 << 20 * (strconv.IntSize / 8)
