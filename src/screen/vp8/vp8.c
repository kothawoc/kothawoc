#include "vp8.h"
#include <stdlib.h>
#include <string.h>
#include <vpx/vp8cx.h>
#include <vpx/vp8dx.h>
#include <vpx/vpx_decoder.h>
#include <vpx/vpx_encoder.h>

struct enc {
	vpx_codec_ctx_t c;
	vpx_codec_enc_cfg_t cfg;
	vpx_image_t *img;
	uint8_t *row; // two rows of the smaller picture
	const vpx_codec_cx_pkt_t *pkt;
};

enc *enc_new(int w, int h, int kbps, int threads) {
	enc *e = calloc(1, sizeof *e);
	if (!e) return NULL;
	e->img = vpx_img_alloc(NULL, VPX_IMG_FMT_I420, w, h, 32);
	e->row = malloc((size_t)(w + 1) * 4 * 2);
	if (!e->img || !e->row || vpx_codec_enc_config_default(vpx_codec_vp8_cx(), &e->cfg, 0)) goto bad;
	e->cfg.g_w = w;
	e->cfg.g_h = h;
	e->cfg.g_threads = threads;
	e->cfg.g_timebase.num = 1;
	e->cfg.g_timebase.den = 1000;
	e->cfg.g_lag_in_frames = 0;
	e->cfg.rc_end_usage = VPX_CBR;
	e->cfg.rc_target_bitrate = kbps;
	e->cfg.rc_min_quantizer = 4;
	e->cfg.rc_max_quantizer = 63;
	e->cfg.rc_undershoot_pct = 100;
	e->cfg.rc_overshoot_pct = 15;
	e->cfg.rc_buf_initial_sz = 500;
	e->cfg.rc_buf_optimal_sz = 600;
	e->cfg.rc_buf_sz = 1000;
	e->cfg.kf_mode = VPX_KF_DISABLED; // whole pictures are only sent when asked for
	if (vpx_codec_enc_init(&e->c, vpx_codec_vp8_cx(), &e->cfg, 0)) goto bad;
	vpx_codec_control(&e->c, VP8E_SET_CPUUSED, -8);
	vpx_codec_control(&e->c, VP8E_SET_SCREEN_CONTENT_MODE, 1);
	vpx_codec_control(&e->c, VP8E_SET_STATIC_THRESHOLD, 1);
	vpx_codec_control(&e->c, VP8E_SET_TOKEN_PARTITIONS, 2);
	return e;
bad:
	vpx_img_free(e->img);
	free(e->row);
	free(e);
	return NULL;
}

int enc_rate(enc *e, int kbps, int floor) {
	e->cfg.rc_min_quantizer = floor;
	e->cfg.rc_target_bitrate = kbps;
	return vpx_codec_enc_config_set(&e->c, &e->cfg);
}

// shrink makes row y of a w by h picture out of a larger one. Each point is the mean
// of what it covers, up to 4 by 4 points of it.
static void shrink(const uint8_t *in, int iw, int ih, int stride, uint8_t *out, int w, int h, int y) {
	int y0 = (int)((int64_t)y * ih / h), y1 = (int)((int64_t)(y + 1) * ih / h);
	int sy = (y1 - y0 + 3) / 4;
	if (y1 <= y0) y1 = y0 + 1;
	if (sy < 1) sy = 1;
	for (int x = 0; x < w; x++, out += 4) {
		int x0 = (int)((int64_t)x * iw / w), x1 = (int)((int64_t)(x + 1) * iw / w);
		int sx = (x1 - x0 + 3) / 4;
		unsigned b = 0, g = 0, r = 0, n = 0;
		if (x1 <= x0) x1 = x0 + 1;
		if (sx < 1) sx = 1;
		for (int j = y0; j < y1; j += sy) {
			const uint8_t *p = in + (size_t)j * stride + 4 * (size_t)x0;
			for (int i = x0; i < x1; i += sx, p += 4 * sx, n++) b += p[0], g += p[1], r += p[2];
		}
		out[0] = b / n, out[1] = g / n, out[2] = r / n;
	}
}

static void luma(const uint8_t *restrict p, uint8_t *restrict y, int w) {
	for (int x = 0; x < w; x++)
		y[x] = (uint8_t)((66 * p[4 * x + 2] + 129 * p[4 * x + 1] + 25 * p[4 * x] + 4224) >> 8);
}

static void convert(enc *e, const uint8_t *in, int iw, int ih, int stride) {
	int w = e->cfg.g_w, h = e->cfg.g_h;
	for (int y = 0; y < h; y += 2) {
		const uint8_t *a, *b;
		if (iw == w && ih == h) {
			a = in + (size_t)y * stride;
			b = y + 1 < h ? a + stride : a;
		} else {
			shrink(in, iw, ih, stride, e->row, w, h, y);
			a = b = e->row;
			if (y + 1 < h) shrink(in, iw, ih, stride, e->row + 4 * (size_t)w, w, h, y + 1), b = a + 4 * (size_t)w;
		}
		luma(a, e->img->planes[0] + (size_t)y * e->img->stride[0], w);
		if (y + 1 < h) luma(b, e->img->planes[0] + (size_t)(y + 1) * e->img->stride[0], w);
		uint8_t *restrict u = e->img->planes[1] + (size_t)(y / 2) * e->img->stride[1];
		uint8_t *restrict v = e->img->planes[2] + (size_t)(y / 2) * e->img->stride[2];
		for (int x = 0; x < (w + 1) / 2; x++) {
			int i = 8 * x, j = 2 * x + 1 < w ? i + 4 : i;
			int B = a[i] + a[j] + b[i] + b[j], G = a[i + 1] + a[j + 1] + b[i + 1] + b[j + 1], R = a[i + 2] + a[j + 2] + b[i + 2] + b[j + 2];
			u[x] = (uint8_t)((-38 * R - 74 * G + 112 * B + 131584) >> 10);
			v[x] = (uint8_t)((112 * R - 94 * G - 18 * B + 131584) >> 10);
		}
	}
}

int enc_do(enc *e, const uint8_t *in, int iw, int ih, int stride, int64_t ms, int took, int key) {
	vpx_codec_iter_t it = NULL;
	convert(e, in, iw, ih, stride);
	e->pkt = NULL;
	if (vpx_codec_encode(&e->c, e->img, ms, took, key ? VPX_EFLAG_FORCE_KF : 0, VPX_DL_REALTIME)) return -1;
	while ((e->pkt = vpx_codec_get_cx_data(&e->c, &it)))
		if (e->pkt->kind == VPX_CODEC_CX_FRAME_PKT) return (int)e->pkt->data.frame.sz;
	return 0;
}

const void *enc_data(enc *e) { return e->pkt->data.frame.buf; }
int enc_key(enc *e) { return (e->pkt->data.frame.flags & VPX_FRAME_IS_KEY) != 0; }
int enc_quantizer(enc *e) {
	int q = 0;
	vpx_codec_control(&e->c, VP8E_GET_LAST_QUANTIZER_64, &q);
	return q;
}

void enc_free(enc *e) {
	vpx_codec_destroy(&e->c);
	vpx_img_free(e->img);
	free(e->row);
	free(e);
}

struct dec {
	vpx_codec_ctx_t c;
	vpx_image_t *img;
};

dec *dec_new(int threads) {
	dec *d = calloc(1, sizeof *d);
	vpx_codec_dec_cfg_t cfg = {.threads = threads};
	if (d && vpx_codec_dec_init(&d->c, vpx_codec_vp8_dx(), &cfg, 0)) {
		free(d);
		d = NULL;
	}
	return d;
}

int dec_do(dec *d, const uint8_t *data, int n, int most, int *w, int *h) {
	vpx_codec_stream_info_t si = {.sz = sizeof si};
	vpx_codec_iter_t it = NULL;
	d->img = NULL;
	// The size is in whole pictures. It is looked at first, as it says how much
	// memory is taken.
	if (n > 0 && !(data[0] & 1)) {
		if (vpx_codec_peek_stream_info(vpx_codec_vp8_dx(), data, n, &si) || !si.w || !si.h || (int64_t)si.w * si.h > most) return -1;
	}
	if (vpx_codec_decode(&d->c, data, n, NULL, 0)) return -1;
	d->img = vpx_codec_get_frame(&d->c, &it);
	if (!d->img) return 0;
	if (d->img->fmt != VPX_IMG_FMT_I420 && d->img->fmt != VPX_IMG_FMT_YV12) return -1;
	*w = d->img->d_w;
	*h = d->img->d_h;
	return 1;
}

static inline uint8_t clip(int v) { return v < 0 ? 0 : v > 255 ? 255 : (uint8_t)v; }

void dec_copy(dec *d, uint8_t *out) {
	int w = d->img->d_w, h = d->img->d_h;
	for (int y = 0; y < h; y++) {
		const uint8_t *restrict Y = d->img->planes[0] + (size_t)y * d->img->stride[0];
		const uint8_t *restrict U = d->img->planes[1] + (size_t)(y / 2) * d->img->stride[1];
		const uint8_t *restrict V = d->img->planes[2] + (size_t)(y / 2) * d->img->stride[2];
		uint8_t *restrict o = out + (size_t)y * 4 * w;
		for (int x = 0; x < w; x++) {
			int c = 298 * (Y[x] - 16) + 128, u = U[x / 2] - 128, v = V[x / 2] - 128;
			o[4 * x] = clip((c + 516 * u) >> 8);
			o[4 * x + 1] = clip((c - 100 * u - 208 * v) >> 8);
			o[4 * x + 2] = clip((c + 409 * v) >> 8);
			o[4 * x + 3] = 255;
		}
	}
}

void dec_free(dec *d) {
	vpx_codec_destroy(&d->c);
	free(d);
}
