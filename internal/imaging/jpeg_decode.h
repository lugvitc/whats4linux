#ifndef W4L_JPEG_DECODE_H
#define W4L_JPEG_DECODE_H

#include <stddef.h>

/* Results of w4l_jpeg_info / w4l_jpeg_decode. */
enum {
	W4L_JPEG_OK = 0,
	W4L_JPEG_ERROR = 1,       /* libjpeg error (message in errbuf) */
	W4L_JPEG_UNSUPPORTED = 2, /* CMYK/YCCK: no RGB conversion */
	W4L_JPEG_MISMATCH = 3,    /* the scaled size is not the expected one */
};

#define W4L_JPEG_ERRLEN 200

/* The input is data[0:len], or, when fd >= 0, the file fd read from offset
 * 0 with pread (64 KiB at a time; the file offset is not used). */
int w4l_jpeg_info(const unsigned char *data, size_t len, int fd, int *w, int *h, char *errbuf);
int w4l_jpeg_decode(const unsigned char *data, size_t len, int fd, int scale_num,
                    unsigned char *out, int out_w, int out_h, int stride, char *errbuf);

#endif
