#include "camera.h"
#include <pipewire/pipewire.h>
#include <pthread.h>
#include <spa/param/video/format-utils.h>
#include <stdlib.h>
#include <string.h>

enum { RATE = 25 };

struct camera {
	struct pw_thread_loop *loop;
	struct pw_context *context;
	struct pw_core *core;
	struct pw_stream *stream;
	struct spa_source *timer;
	struct spa_hook on_core, on_stream;
	int w, h;

	pthread_mutex_t mu; // for what follows
	uint8_t *pix;
	int state;
};

static void set(camera *c, int state) {
	pthread_mutex_lock(&c->mu);
	if (c->state >= 0) c->state = state;
	pthread_mutex_unlock(&c->mu);
}

static void core_error(void *data, uint32_t id, int seq, int res, const char *message) {
	if (id == PW_ID_CORE) set(data, -1);
}

static const struct pw_core_events core_events = {PW_VERSION_CORE_EVENTS, .error = core_error};

static void changed(void *data, enum pw_stream_state old, enum pw_stream_state now, const char *error) {
	camera *c = data;
	struct timespec first = {0, 1}, every = {0, SPA_NSEC_PER_SEC / RATE}, never = {0, 0};
	int on = now == PW_STREAM_STATE_STREAMING;
	// Nothing is drawn while no program looks.
	pw_loop_update_timer(pw_thread_loop_get_loop(c->loop), c->timer, on ? &first : &never, on ? &every : &never, false);
	set(c, now == PW_STREAM_STATE_ERROR ? -1 : on);
}

static void param(void *data, uint32_t id, const struct spa_pod *p) {
	camera *c = data;
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	if (!p || id != SPA_PARAM_Format) return;
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers,
		SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 16), SPA_PARAM_BUFFERS_blocks, SPA_POD_Int(1),
		SPA_PARAM_BUFFERS_size, SPA_POD_Int(c->w * 2 * c->h), SPA_PARAM_BUFFERS_stride, SPA_POD_Int(c->w * 2),
		SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int((1 << SPA_DATA_MemPtr) | (1 << SPA_DATA_MemFd)));
	pw_stream_update_params(c->stream, out, 1);
}

static void process(void *data) {
	camera *c = data;
	struct pw_buffer *b = pw_stream_dequeue_buffer(c->stream);
	if (!b) return;
	struct spa_data *d = &b->buffer->datas[0];
	uint32_t size = c->w * 2 * c->h;
	d->chunk->offset = 0;
	d->chunk->stride = c->w * 2;
	d->chunk->size = 0;
	if (d->data && d->maxsize >= size) {
		pthread_mutex_lock(&c->mu);
		memcpy(d->data, c->pix, size);
		pthread_mutex_unlock(&c->mu);
		d->chunk->size = size;
	}
	pw_stream_queue_buffer(c->stream, b);
}

static void tick(void *data, uint64_t n) { pw_stream_trigger_process(((camera *)data)->stream); }

static const struct pw_stream_events stream_events = {PW_VERSION_STREAM_EVENTS, .state_changed = changed, .param_changed = param, .process = process};

void camera_close(camera *c) {
	if (c->loop) pw_thread_loop_stop(c->loop);
	if (c->stream) pw_stream_destroy(c->stream);
	if (c->timer) pw_loop_destroy_source(pw_thread_loop_get_loop(c->loop), c->timer);
	if (c->core) pw_core_disconnect(c->core);
	if (c->context) pw_context_destroy(c->context);
	if (c->loop) pw_thread_loop_destroy(c->loop);
	pthread_mutex_destroy(&c->mu);
	free(c->pix);
	free(c);
}

static pthread_once_t once = PTHREAD_ONCE_INIT;
static void init(void) { pw_init(NULL, NULL); }

camera *camera_open(int fd, const char *name, const char *title, int w, int h) {
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	pthread_once(&once, init);
	camera *c = calloc(1, sizeof *c);
	if (!c) return NULL;
	pthread_mutex_init(&c->mu, NULL);
	c->w = w;
	c->h = h;
	if (!(c->pix = malloc((size_t)w * h * 2))) goto bad;
	for (size_t i = 0; i < (size_t)w * h * 2; i += 2) c->pix[i] = 16, c->pix[i + 1] = 128; // black
	if (!(c->loop = pw_thread_loop_new("camera", NULL))) goto bad;
	if (!(c->context = pw_context_new(pw_thread_loop_get_loop(c->loop), NULL, 0))) goto bad;
	c->core = fd < 0 ? pw_context_connect(c->context, NULL, 0) : pw_context_connect_fd(c->context, fd, NULL, 0);
	if (!c->core) goto bad;
	pw_core_add_listener(c->core, &c->on_core, &core_events, c);
	// The role is what browsers look for.
	c->stream = pw_stream_new(c->core, name, pw_properties_new(PW_KEY_MEDIA_CLASS, "Video/Source", PW_KEY_MEDIA_TYPE, "Video",
		PW_KEY_MEDIA_CATEGORY, "Capture", PW_KEY_MEDIA_ROLE, "Camera", PW_KEY_NODE_NAME, name, PW_KEY_NODE_DESCRIPTION, title,
		PW_KEY_NODE_NICK, title, NULL));
	if (!c->stream) goto bad;
	if (!(c->timer = pw_loop_add_timer(pw_thread_loop_get_loop(c->loop), tick, c))) goto bad;
	pw_stream_add_listener(c->stream, &c->on_stream, &stream_events, c);
	// As ordinary cameras have it. Not all programs know other kinds.
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
		SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video),
		SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
		SPA_FORMAT_VIDEO_format, SPA_POD_Id(SPA_VIDEO_FORMAT_YUY2),
		SPA_FORMAT_VIDEO_size, SPA_POD_Rectangle(&SPA_RECTANGLE(w, h)),
		SPA_FORMAT_VIDEO_framerate, SPA_POD_Fraction(&SPA_FRACTION(RATE, 1)));
	if (pw_stream_connect(c->stream, PW_DIRECTION_OUTPUT, PW_ID_ANY, PW_STREAM_FLAG_DRIVER | PW_STREAM_FLAG_MAP_BUFFERS, out, 1) < 0) goto bad;
	if (pw_thread_loop_start(c->loop) < 0) goto bad;
	return c;
bad:
	camera_close(c);
	return NULL;
}

void camera_show(camera *c, const uint8_t *pix) {
	pthread_mutex_lock(&c->mu);
	memcpy(c->pix, pix, (size_t)c->w * c->h * 2);
	pthread_mutex_unlock(&c->mu);
}

int camera_state(camera *c) {
	pthread_mutex_lock(&c->mu);
	int s = c->state;
	pthread_mutex_unlock(&c->mu);
	return s;
}

void camera_convert(const uint8_t *in, int iw, int ih, int stride, uint8_t *out, int w, int h) {
	// As large as fits, with black beside it.
	int pw = w, ph = (int)((int64_t)ih * w / iw);
	if (ph > h) ph = h, pw = (int)((int64_t)iw * h / ih);
	pw = pw < 2 ? 2 : pw & ~1;
	if (ph < 1) ph = 1;
	int left = (w - pw) / 2 & ~1, top = (h - ph) / 2;
	for (size_t i = 0; i < (size_t)w * h * 2; i += 2) out[i] = 16, out[i + 1] = 128;
	for (int y = 0; y < ph; y++) {
		const uint8_t *row = in + (size_t)((int64_t)y * ih / ph) * stride;
		uint8_t *o = out + ((size_t)(y + top) * w + left) * 2;
		for (int x = 0; x < pw; x += 2, o += 4) {
			const uint8_t *p = row + 4 * (size_t)((int64_t)x * iw / pw), *q = row + 4 * (size_t)((int64_t)(x + 1) * iw / pw);
			int b = p[0] + q[0], g = p[1] + q[1], r = p[2] + q[2];
			o[0] = (66 * p[2] + 129 * p[1] + 25 * p[0] + 128 >> 8) + 16;
			o[1] = (-38 * r - 74 * g + 112 * b + 256 >> 9) + 128;
			o[2] = (66 * q[2] + 129 * q[1] + 25 * q[0] + 128 >> 8) + 16;
			o[3] = (112 * r - 94 * g - 18 * b + 256 >> 9) + 128;
		}
	}
}
