#ifndef W4L_JPEG_DECODE_H
#define W4L_JPEG_DECODE_H

#include <stddef.h>
#include <stdint.h>

/* Results of w4l_jpeg_info / w4l_jpeg_decode. */
enum {
	W4L_JPEG_OK = 0,
	W4L_JPEG_ERROR = 1,       /* libjpeg error (message in errbuf) */
	W4L_JPEG_UNSUPPORTED = 2, /* CMYK/YCCK: no RGB conversion */
	W4L_JPEG_MISMATCH = 3,    /* the scaled size is not the expected one */
	W4L_JPEG_LIMIT = 4,       /* over the memory or scan limit (message in errbuf) */
};

/* What w4l_jpeg_info reads from the headers. */
struct w4l_jpeg_info {
	int w, h;
	long long coef_bytes; /* full-image coefficient buffer (multi-scan files), else 0 */
	int full_only;        /* no DCT scaling (lossless): decodes at full size only */
};

#define W4L_JPEG_ERRLEN 200

/* The input is data[0:len], or, when fd >= 0, the file fd read from offset
 * 0 with pread (64 KiB at a time; the file offset is not used). */
int w4l_jpeg_info(const unsigned char *data, size_t len, intptr_t fd, struct w4l_jpeg_info *info, char *errbuf);
/* max_memory bounds libjpeg's working memory (max_memory_to_use), max_scans
 * the scans of a multi-scan file. */
int w4l_jpeg_decode(const unsigned char *data, size_t len, intptr_t fd, int scale_num,
                    long max_memory, int max_scans,
                    unsigned char *out, int out_w, int out_h, int stride, char *errbuf);

#endif
