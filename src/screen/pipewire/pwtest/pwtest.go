//go:build pipewire

// Package pwtest is a desktop that shows a made-up screen through PipeWire, for
// tests.
package pwtest

/*
#cgo pkg-config: libpipewire-0.3
#include <pipewire/pipewire.h>
#include <spa/param/video/format-utils.h>
#include <stdlib.h>

struct source {
	struct pw_thread_loop *loop;
	struct pw_stream *stream;
	struct spa_hook hook;
	struct spa_source *timer;
	int w, h, n, rgb;
};

static void param(void *data, uint32_t id, const struct spa_pod *p) {
	struct source *s = data;
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	if (!p || id != SPA_PARAM_Format) return;
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers,
		SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 8), SPA_PARAM_BUFFERS_blocks, SPA_POD_Int(1),
		SPA_PARAM_BUFFERS_size, SPA_POD_Int((s->w * 4 + 32) * s->h), SPA_PARAM_BUFFERS_stride, SPA_POD_Int(s->w * 4 + 32),
		SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int(1 << SPA_DATA_MemFd));
	pw_stream_update_params(s->stream, out, 1);
}

static void process(void *data) {
	struct source *s = data;
	struct pw_buffer *b = pw_stream_dequeue_buffer(s->stream);
	if (!b) return;
	struct spa_data *d = &b->buffer->datas[0];
	int stride = s->w * 4 + 32;
	s->n++;
	d->chunk->offset = 0;
	d->chunk->stride = stride;
	d->chunk->size = s->n % 3 == 0 ? 0 : stride * s->h; // sometimes there is nothing new
	uint8_t *p = d->data;
	if (p) for (int y = 0; y < s->h; y++) for (int x = 0; x < s->w; x++) {
		uint8_t *q = p + y * stride + 4 * x;
		q[s->rgb ? 2 : 0] = d->chunk->size ? 10 : 99, q[1] = y, q[s->rgb ? 0 : 2] = x, q[3] = 0;
	}
	pw_stream_queue_buffer(s->stream, b);
}

static void tick(void *data, uint64_t n) { pw_stream_trigger_process(((struct source *)data)->stream); }

static const struct pw_stream_events events = {PW_VERSION_STREAM_EVENTS, .param_changed = param, .process = process};

static struct source *start(int w, int h, int rgb) {
	uint8_t b[1024];
	struct spa_pod_builder sb = SPA_POD_BUILDER_INIT(b, sizeof b);
	const struct spa_pod *out[1];
	struct timespec t = {0, 1}, every = {0, 40000000};
	struct source *s = calloc(1, sizeof *s);
	pw_init(NULL, NULL);
	s->w = w, s->h = h, s->rgb = rgb;
	s->loop = pw_thread_loop_new("source", NULL);
	s->stream = pw_stream_new_simple(pw_thread_loop_get_loop(s->loop), "source", pw_properties_new(PW_KEY_MEDIA_CLASS, "Video/Source", PW_KEY_NODE_NAME, "made-up", NULL), &events, s);
	if (!s->stream) return NULL;
	out[0] = spa_pod_builder_add_object(&sb, SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat,
		SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video), SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
		SPA_FORMAT_VIDEO_format, SPA_POD_Id(rgb ? SPA_VIDEO_FORMAT_RGBx : SPA_VIDEO_FORMAT_BGRx), SPA_FORMAT_VIDEO_size, SPA_POD_Rectangle(&SPA_RECTANGLE(w, h)),
		SPA_FORMAT_VIDEO_framerate, SPA_POD_Fraction(&SPA_FRACTION(25, 1)));
	if (pw_stream_connect(s->stream, PW_DIRECTION_OUTPUT, PW_ID_ANY, PW_STREAM_FLAG_DRIVER | PW_STREAM_FLAG_MAP_BUFFERS, out, 1) < 0) return NULL;
	s->timer = pw_loop_add_timer(pw_thread_loop_get_loop(s->loop), tick, s);
	pw_loop_update_timer(pw_thread_loop_get_loop(s->loop), s->timer, &t, &every, false);
	pw_thread_loop_start(s->loop);
	return s;
}

static uint32_t node(struct source *s) {
	pw_thread_loop_lock(s->loop);
	uint32_t n = pw_stream_get_node_id(s->stream);
	pw_thread_loop_unlock(s->loop);
	return n;
}

static void stop(struct source *s) {
	pw_thread_loop_stop(s->loop);
	pw_stream_destroy(s->stream);
	pw_thread_loop_destroy(s->loop);
	free(s);
}
*/
import "C"

import (
	"errors"
	"time"
)

// Source is a screen where blue is 10, green is y and red is x.
type Source struct{ s *C.struct_source }

// Start uses the PipeWire that the environment names.
func Start(w, h int, rgb bool) (*Source, error) {
	r := C.int(0)
	if rgb {
		r = 1
	}
	s := C.start(C.int(w), C.int(h), r)
	if s == nil {
		return nil, errors.New("no source")
	}
	return &Source{s}, nil
}

// Node waits for its number.
func (s *Source) Node() uint32 {
	for range 100 {
		if n := uint32(C.node(s.s)); n != 0xffffffff {
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0
}

func (s *Source) Stop() { C.stop(s.s) }
