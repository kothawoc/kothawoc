#include <stdint.h>

typedef struct enc enc;
typedef struct dec dec;

enc *enc_new(int w, int h, int kbps, int threads);
int enc_rate(enc *e, int kbps, int floor);
int enc_do(enc *e, const uint8_t *in, int iw, int ih, int stride, int64_t ms, int took, int key);
const void *enc_data(enc *e);
int enc_key(enc *e);
int enc_quantizer(enc *e);
void enc_free(enc *e);

dec *dec_new(int threads);
int dec_do(dec *d, const uint8_t *data, int n, int most, int *w, int *h);
void dec_copy(dec *d, uint8_t *out);
void dec_free(dec *d);
