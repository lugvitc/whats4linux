// libjpeg(-turbo) decoding with DCT scaling (scale_num/8): the decoder
// produces the reduced picture directly, without a full-size buffer
// (progressive files still keep their coefficients). Errors longjmp back
// here instead of exit()ing; warnings (corrupt data) are ignored.

#include <errno.h>
#include <setjmp.h>
#include <stdio.h>
#include <string.h>
#include <sys/types.h>
#include <unistd.h>

#include <jpeglib.h>
#include <jerror.h>

#include "jpeg_decode.h"

struct w4l_jpeg_err {
	struct jpeg_error_mgr pub;
	jmp_buf jump;
	char *msg;
	volatile int limit; /* the error is a limit (memory, scans); volatile: read after longjmp */
};

static void w4l_error_exit(j_common_ptr cinfo) {
	struct w4l_jpeg_err *e = (struct w4l_jpeg_err *)cinfo->err;
	char buf[JMSG_LENGTH_MAX];
	(*cinfo->err->format_message)(cinfo, buf);
	snprintf(e->msg, W4L_JPEG_ERRLEN, "%s", buf);
	if (cinfo->err->msg_code == JERR_OUT_OF_MEMORY || cinfo->err->msg_code == JERR_NO_BACKING_STORE) {
		e->limit = 1; /* over max_memory_to_use */
	}
	longjmp(e->jump, 1);
}

/* A progress monitor that stops a file with more than max_scans scans
 * (each scan of a progressive file is another pass over the
 * coefficients). */
struct w4l_progress {
	struct jpeg_progress_mgr pub;
	int max_scans;
};

static void w4l_progress_monitor(j_common_ptr cinfo) {
	struct w4l_progress *p = (struct w4l_progress *)cinfo->progress;
	j_decompress_ptr d = (j_decompress_ptr)cinfo;
	if (d->input_scan_number > p->max_scans) {
		struct w4l_jpeg_err *e = (struct w4l_jpeg_err *)cinfo->err;
		snprintf(e->msg, W4L_JPEG_ERRLEN, "more than %d scans", p->max_scans);
		e->limit = 1;
		longjmp(e->jump, 1);
	}
}

static void w4l_emit_message(j_common_ptr cinfo, int level) {
	(void)cinfo;
	(void)level;
}

static void w4l_output_message(j_common_ptr cinfo) { (void)cinfo; }

/* Positional reads keep the caller's file offset intact. Windows uses
 * os.File.ReadAt via a runtime/cgo handle, not a C runtime descriptor. */
#ifdef _WIN32
extern int w4l_jpeg_read_at(intptr_t handle, void *dst, int length, int64_t offset);
#endif
#define W4L_FD_BUF 65536

struct w4l_fd_src {
	struct jpeg_source_mgr pub;
	intptr_t fd;
	int64_t off;
	JOCTET buf[W4L_FD_BUF];
};

static void w4l_fd_init(j_decompress_ptr cinfo) { (void)cinfo; }

static boolean w4l_fd_fill(j_decompress_ptr cinfo) {
	struct w4l_fd_src *src = (struct w4l_fd_src *)cinfo->src;
#ifdef _WIN32
	int n = w4l_jpeg_read_at(src->fd, src->buf, W4L_FD_BUF, src->off);
#else
	ssize_t n;
	do {
		n = pread(src->fd, src->buf, W4L_FD_BUF, src->off);
	} while (n < 0 && errno == EINTR);
#endif
	if (n < 0) {
		ERREXIT(cinfo, JERR_FILE_READ);
	}
	if (n == 0) { /* end of file: a fake EOI, like libjpeg's own sources */
		WARNMS(cinfo, JWRN_JPEG_EOF);
		src->buf[0] = (JOCTET)0xFF;
		src->buf[1] = (JOCTET)JPEG_EOI;
		n = 2;
	} else {
		src->off += n;
	}
	src->pub.next_input_byte = src->buf;
	src->pub.bytes_in_buffer = (size_t)n;
	return TRUE;
}

static void w4l_fd_skip(j_decompress_ptr cinfo, long num_bytes) {
	struct w4l_fd_src *src = (struct w4l_fd_src *)cinfo->src;
	if (num_bytes <= 0) {
		return;
	}
	if ((size_t)num_bytes <= src->pub.bytes_in_buffer) {
		src->pub.next_input_byte += num_bytes;
		src->pub.bytes_in_buffer -= (size_t)num_bytes;
		return;
	}
	src->off += (int64_t)(num_bytes - (long)src->pub.bytes_in_buffer);
	src->pub.bytes_in_buffer = 0;
}

static void w4l_fd_term(j_decompress_ptr cinfo) { (void)cinfo; }

static void w4l_fd_src(j_decompress_ptr cinfo, intptr_t fd) {
	struct w4l_fd_src *src = (struct w4l_fd_src *)(*cinfo->mem->alloc_small)(
	    (j_common_ptr)cinfo, JPOOL_PERMANENT, sizeof(struct w4l_fd_src));
	src->fd = fd;
	src->off = 0;
	src->pub.init_source = w4l_fd_init;
	src->pub.fill_input_buffer = w4l_fd_fill;
	src->pub.skip_input_data = w4l_fd_skip;
	src->pub.resync_to_restart = jpeg_resync_to_restart;
	src->pub.term_source = w4l_fd_term;
	src->pub.bytes_in_buffer = 0;
	src->pub.next_input_byte = NULL;
	cinfo->src = &src->pub;
}

/* w4l_open sets up cinfo on data (or fd) and reads the header. Must be
 * called right after setjmp(err.jump). */
static void w4l_open(struct jpeg_decompress_struct *cinfo, struct w4l_jpeg_err *err,
                     const unsigned char *data, size_t len, intptr_t fd, long max_memory) {
	(void)err;
	jpeg_create_decompress(cinfo);
	if (max_memory > 0) {
		cinfo->mem->max_memory_to_use = max_memory;
	}
	if (fd >= 0) {
		w4l_fd_src(cinfo, fd);
	} else {
		jpeg_mem_src(cinfo, (unsigned char *)data, (unsigned long)len);
	}
	jpeg_read_header(cinfo, TRUE);
}

static void w4l_init_err(struct jpeg_decompress_struct *cinfo, struct w4l_jpeg_err *err, char *errbuf) {
	memset(cinfo, 0, sizeof(*cinfo));
	cinfo->err = jpeg_std_error(&err->pub);
	err->pub.error_exit = w4l_error_exit;
	err->pub.emit_message = w4l_emit_message;
	err->pub.output_message = w4l_output_message;
	err->msg = errbuf;
	err->limit = 0;
	errbuf[0] = 0;
}

int w4l_jpeg_info(const unsigned char *data, size_t len, intptr_t fd, struct w4l_jpeg_info *info, char *errbuf) {
	struct jpeg_decompress_struct cinfo;
	struct w4l_jpeg_err err;
	if (fd < 0 && len == 0) {
		snprintf(errbuf, W4L_JPEG_ERRLEN, "empty input");
		return W4L_JPEG_ERROR;
	}
	w4l_init_err(&cinfo, &err, errbuf);
	if (setjmp(err.jump)) {
		jpeg_destroy_decompress(&cinfo);
		return W4L_JPEG_ERROR;
	}
	w4l_open(&cinfo, &err, data, len, fd, 0);
	info->w = (int)cinfo.image_width;
	info->h = (int)cinfo.image_height;
	/* A multi-scan file (progressive, or sequential non-interleaved) keeps
	 * a coefficient buffer of the whole image: 64 16-bit values a block. */
	info->coef_bytes = 0;
	if (jpeg_has_multiple_scans(&cinfo)) {
		for (int i = 0; i < cinfo.num_components; i++) {
			jpeg_component_info *c = &cinfo.comp_info[i];
			info->coef_bytes += (long long)c->width_in_blocks * (long long)c->height_in_blocks *
			                    (long long)(DCTSIZE2 * sizeof(JCOEF));
		}
	}
	/* Lossless files have no DCT to scale: 1/8 leaves the size unchanged. */
	cinfo.scale_num = 1;
	cinfo.scale_denom = 8;
	jpeg_calc_output_dimensions(&cinfo);
	info->full_only = cinfo.output_width != (cinfo.image_width + 7) / 8 ||
	                  cinfo.output_height != (cinfo.image_height + 7) / 8;
	int rc = W4L_JPEG_OK;
	if (cinfo.jpeg_color_space == JCS_CMYK || cinfo.jpeg_color_space == JCS_YCCK) {
		rc = W4L_JPEG_UNSUPPORTED;
	}
	jpeg_destroy_decompress(&cinfo);
	return rc;
}

int w4l_jpeg_decode(const unsigned char *data, size_t len, intptr_t fd, int scale_num,
                    long max_memory, int max_scans,
                    unsigned char *out, int out_w, int out_h, int stride, char *errbuf) {
	struct jpeg_decompress_struct cinfo;
	struct w4l_jpeg_err err;
	struct w4l_progress progress;
	if (fd < 0 && len == 0) {
		snprintf(errbuf, W4L_JPEG_ERRLEN, "empty input");
		return W4L_JPEG_ERROR;
	}
	w4l_init_err(&cinfo, &err, errbuf);
	if (setjmp(err.jump)) {
		jpeg_destroy_decompress(&cinfo);
		return err.limit ? W4L_JPEG_LIMIT : W4L_JPEG_ERROR;
	}
	w4l_open(&cinfo, &err, data, len, fd, max_memory);
	progress.pub.progress_monitor = w4l_progress_monitor;
	progress.max_scans = max_scans;
	cinfo.progress = &progress.pub;
	if (cinfo.jpeg_color_space == JCS_CMYK || cinfo.jpeg_color_space == JCS_YCCK) {
		jpeg_destroy_decompress(&cinfo);
		return W4L_JPEG_UNSUPPORTED;
	}
	cinfo.scale_num = (unsigned int)scale_num;
	cinfo.scale_denom = 8;
#ifdef JCS_EXTENSIONS
	cinfo.out_color_space = JCS_EXT_RGBA;
	const int expand = 0;
#else
	cinfo.out_color_space = JCS_RGB;
	const int expand = 1;
#endif
	jpeg_calc_output_dimensions(&cinfo);
	if ((int)cinfo.output_width != out_w || (int)cinfo.output_height != out_h ||
	    (int)cinfo.output_components != (expand ? 3 : 4)) {
		jpeg_destroy_decompress(&cinfo);
		return W4L_JPEG_MISMATCH;
	}
	jpeg_start_decompress(&cinfo);
	while (cinfo.output_scanline < cinfo.output_height) {
		JSAMPROW row = out + (size_t)cinfo.output_scanline * (size_t)stride;
		if (jpeg_read_scanlines(&cinfo, &row, 1) != 1) {
			break;
		}
		if (expand) { /* RGB -> RGBA in place, from the end */
			for (int x = out_w - 1; x >= 0; x--) {
				row[x * 4 + 3] = 0xFF;
				row[x * 4 + 2] = row[x * 3 + 2];
				row[x * 4 + 1] = row[x * 3 + 1];
				row[x * 4 + 0] = row[x * 3 + 0];
			}
		}
	}
	int rc = cinfo.output_scanline == cinfo.output_height ? W4L_JPEG_OK : W4L_JPEG_ERROR;
	if (rc != W4L_JPEG_OK) {
		snprintf(errbuf, W4L_JPEG_ERRLEN, "decoder stopped at line %u of %u",
		         cinfo.output_scanline, cinfo.output_height);
	}
	jpeg_abort_decompress(&cinfo);
	jpeg_destroy_decompress(&cinfo);
	return rc;
}
