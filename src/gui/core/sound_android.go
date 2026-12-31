package main

/*
#cgo LDFLAGS: -laaudio
#include <aaudio/AAudio.h>

static int sg_sound_open(AAudioStream **s) {
	AAudioStreamBuilder *b;
	int r = AAudio_createStreamBuilder(&b);
	if (r != AAUDIO_OK)
		return r;
	AAudioStreamBuilder_setFormat(b, AAUDIO_FORMAT_PCM_FLOAT);
	AAudioStreamBuilder_setChannelCount(b, 2);
	AAudioStreamBuilder_setSampleRate(b, 48000);
	AAudioStreamBuilder_setPerformanceMode(b, AAUDIO_PERFORMANCE_MODE_POWER_SAVING);
	r = AAudioStreamBuilder_openStream(b, s);
	AAudioStreamBuilder_delete(b);
	if (r == AAUDIO_OK && (r = AAudioStream_requestStart(*s)) != AAUDIO_OK)
		AAudioStream_close(*s);
	return r;
}

static int sg_sound_write(AAudioStream *s, float *b, int frames) {
	return AAudioStream_write(s, b, frames, 1000000000LL);
}

static void sg_sound_close(AAudioStream *s) {
	AAudioStream_requestStop(s);
	AAudioStream_close(s);
}
*/
import "C"

import (
	goctx "context" // main.go has another context
	"errors"
	"unsafe"

	"personalsync/sound"
)

func playSound(ctx goctx.Context, fill func([]float32)) error {
	const frames = 480
	b := make([]float32, frames*sound.Channels)
	for ctx.Err() == nil {
		var s *C.AAudioStream
		if C.sg_sound_open(&s) != C.AAUDIO_OK {
			return errors.New("Android plays no sound now")
		}
		var r C.int
		for ctx.Err() == nil && r >= 0 {
			fill(b)
			r = C.sg_sound_write(s, (*C.float)(unsafe.Pointer(&b[0])), frames)
		}
		C.sg_sound_close(s)
		// Another loudspeaker, or headphones: open it afresh.
		if r < 0 && r != C.AAUDIO_ERROR_DISCONNECTED {
			return errors.New("Android has stopped the sound")
		}
	}
	return ctx.Err()
}
