

#include "pipewire.h"
#include <pipewire/pipewire.h>
#include <pthread.h>
#include <spa/param/video/format-utils.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>

struct cast {
	struct pw_thread_loop *loop;
	struct pw_context *context;
	struct pw_core *core;
	struct pw_stream *stream;
	struct spa_hook on_core, on_stream;
	struct spa_video_info_raw format;

	pthread_mutex_t mu; // for what follows
	uint8_t *pix;
	int w, h;
	int64_t n;
	int over;
};

static void end(cast *c) {
	pthread_mutex_lock(&c->mu);
	c->over = 1;
	pthread_mutex_unlock(&c->mu);
}

static void core_error(void *data, uint32_t id, int seq, int res, const char *message) {
	if (id == PW_ID_CORE) end(data);
}

static const struct pw_core_events core_events = {PW_VERSION_CORE_EVENTS, .error = core_error};

static void changed(void *data, enum pw_stream_state old, enum pw_stream_state now, const char *error) {
	if (now == PW_STREAM_STATE_ERROR || (now == PW_STREAM_STATE_UNCONNECTED && old != PW_STREAM_STATE_UNCONNECTED)) end(data);
}

static void param(void *data, uint32_t id, const struct spa_pod *p) {
	cast *c = data;
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	if (!p || id != SPA_PARAM_Format) return;
	memset(&c->format, 0, sizeof c->format);
	if (spa_format_video_raw_parse(p, &c->format) < 0) return;
	// Ordinary memory only, so that no graphics library is needed to read it.
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers,
		SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 16),
		SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int((1 << SPA_DATA_MemPtr) | (1 << SPA_DATA_MemFd)));
	pw_stream_update_params(c->stream, out, 1);
}

static void take(cast *c, struct spa_buffer *b) {
	struct spa_data *d = &b->datas[0];
	int w = c->format.size.width, h = c->format.size.height, swap;
	if (b->n_datas < 1 || !d->data || w < 1 || h < 1 || w > 16383 || h > 16383) return;
	if (!d->chunk->size || d->chunk->flags & SPA_CHUNK_FLAG_CORRUPTED) return; // nothing new in it
	int stride = d->chunk->stride ? d->chunk->stride : 4 * w;
	size_t start = d->chunk->offset % (d->maxsize ? d->maxsize : 1);
	if (stride < 4 * w || start + (size_t)stride * (h - 1) + 4 * (size_t)w > d->maxsize) return;
	swap = c->format.format == SPA_VIDEO_FORMAT_RGBx || c->format.format == SPA_VIDEO_FORMAT_RGBA;
	const uint8_t *in = (const uint8_t *)d->data + start;
	pthread_mutex_lock(&c->mu);
	if (w != c->w || h != c->h) {
		free(c->pix);
		c->pix = malloc((size_t)w * h * 4);
		c->w = c->pix ? w : 0;
		c->h = c->pix ? h : 0;
	}
	if (c->pix) {
		for (int y = 0; y < h; y++) {
			const uint8_t *restrict i = in + (size_t)y * stride;
			uint8_t *restrict o = c->pix + (size_t)y * 4 * w;
			if (!swap) {
				memcpy(o, i, 4 * (size_t)w);
				continue;
			}
			for (int x = 0; x < w; x++) o[4 * x] = i[4 * x + 2], o[4 * x + 1] = i[4 * x + 1], o[4 * x + 2] = i[4 * x], o[4 * x + 3] = 255;
		}
		c->n++;
	}
	pthread_mutex_unlock(&c->mu);
}

static void process(void *data) {
	cast *c = data;
	struct pw_buffer *b, *newest = NULL;
	while ((b = pw_stream_dequeue_buffer(c->stream))) {
		// One that only tells that the pointer moved must not replace a picture.
		if (newest && b->buffer->datas[0].chunk->size == 0) {
			pw_stream_queue_buffer(c->stream, b);
			continue;
		}
		if (newest) pw_stream_queue_buffer(c->stream, newest);
		newest = b;
	}
	if (newest) {
		take(c, newest->buffer);
		pw_stream_queue_buffer(c->stream, newest);
	}
}

static const struct pw_stream_events stream_events = {PW_VERSION_STREAM_EVENTS, .state_changed = changed, .param_changed = param, .process = process};

void cast_close(cast *c) {
	if (c->loop) pw_thread_loop_stop(c->loop);
	if (c->stream) pw_stream_destroy(c->stream);
	if (c->core) pw_core_disconnect(c->core);
	if (c->context) pw_context_destroy(c->context);
	if (c->loop) pw_thread_loop_destroy(c->loop);
	pthread_mutex_destroy(&c->mu);
	free(c->pix);
	free(c);
}

static pthread_once_t once = PTHREAD_ONCE_INIT;
static void init(void) { pw_init(NULL, NULL); }

cast *cast_open(int fd, uint32_t node) {
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	pthread_once(&once, init);
	cast *c = calloc(1, sizeof *c);
	if (!c) return NULL;
	pthread_mutex_init(&c->mu, NULL);
	if (!(c->loop = pw_thread_loop_new("screen", NULL))) goto bad;
	if (!(c->context = pw_context_new(pw_thread_loop_get_loop(c->loop), NULL, 0))) goto bad;
	if (!(c->core = pw_context_connect_fd(c->context, fd, NULL, 0))) goto bad;
	pw_core_add_listener(c->core, &c->on_core, &core_events, c);
	c->stream = pw_stream_new(c->core, "screen", pw_properties_new(PW_KEY_MEDIA_TYPE, "Video", PW_KEY_MEDIA_CATEGORY, "Capture", PW_KEY_MEDIA_ROLE, "Screen", NULL));
	if (!c->stream) goto bad;
	pw_stream_add_listener(c->stream, &c->on_stream, &stream_events, c);
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
		SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video),
		SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
		SPA_FORMAT_VIDEO_format, SPA_POD_CHOICE_ENUM_Id(5, SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRA, SPA_VIDEO_FORMAT_RGBx, SPA_VIDEO_FORMAT_RGBA),
		SPA_FORMAT_VIDEO_size, SPA_POD_CHOICE_RANGE_Rectangle(&SPA_RECTANGLE(1920, 1080), &SPA_RECTANGLE(1, 1), &SPA_RECTANGLE(16383, 16383)),
		SPA_FORMAT_VIDEO_framerate, SPA_POD_CHOICE_RANGE_Fraction(&SPA_FRACTION(25, 1), &SPA_FRACTION(0, 1), &SPA_FRACTION(60, 1)));
	if (pw_stream_connect(c->stream, PW_DIRECTION_INPUT, node, PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS, out, 1) < 0) goto bad;
	if (pw_thread_loop_start(c->loop) < 0) goto bad;
	return c;
bad:
	cast_close(c);
	return NULL;
}

int64_t cast_size(cast *c, int *w, int *h) {
	pthread_mutex_lock(&c->mu);
	int64_t n = c->over ? -1 : c->n;
	*w = c->w;
	*h = c->h;
	pthread_mutex_unlock(&c->mu);
	return n;
}

int64_t cast_copy(cast *c, uint8_t *out, int w, int h) {
	int64_t n = -1;
	pthread_mutex_lock(&c->mu);
	if (w == c->w && h == c->h) {
		memcpy(out, c->pix, (size_t)w * h * 4);
		n = c->n;
	}
	pthread_mutex_unlock(&c->mu);
	return n;
}
