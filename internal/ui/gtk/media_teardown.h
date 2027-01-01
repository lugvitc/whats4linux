/* Closing GTK's GStreamer media files safely: see media_teardown.c. */
#ifndef W4L_MEDIA_TEARDOWN_H
#define W4L_MEDIA_TEARDOWN_H

#include <stdint.h>
#include <glib.h>

enum { W4L_PLAY_POLL_MS = 25 };

/* Lookup paths of the GStreamer functions (w4l_gst_lookup_path). */
enum { W4L_GST_UNRESOLVED = 0, W4L_GST_GLOBAL = 1, W4L_GST_LIBRARIES = 2 };

/* Test lookup modes (w4l_gst_lookup_reset). */
enum { W4L_LOOKUP_NORMAL = 0, W4L_LOOKUP_NO_GLOBAL = 1, W4L_LOOKUP_NONE = 2 };

int w4l_media_file_clear(uintptr_t mf_ptr);
int w4l_media_file_guardable(uintptr_t mf_ptr);
int w4l_media_file_set_rate(uintptr_t mf_ptr, double rate);
double w4l_media_file_get_rate(uintptr_t mf_ptr);
int w4l_media_file_silence(uintptr_t mf_ptr);
int w4l_media_file_sound(uintptr_t mf_ptr);
int w4l_media_file_server_muted(uintptr_t mf_ptr);
double w4l_media_file_server_volume(uintptr_t mf_ptr);
void w4l_media_file_server_repair(uintptr_t mf_ptr, double volume);

int w4l_play_drains_pending(void);
int w4l_play_offthread_disposals(void);
int w4l_play_abandoned_count(void);
int w4l_play_guarded_count(void);
void w4l_play_drain_states(guint stuck_polls, int *settling, int *stuck, int *quiet);

/* Tests. */
void w4l_gst_lookup_reset(int mode, int layout_skew);
int w4l_gst_lookup_path(void);
int w4l_unguarded_logs(void);

#endif
