#include <stdint.h>

// Whether there is a picture of another number than seen, and its size.
int sg_picture_size(int64_t seen, int *w, int *h);
// Copies the newest if it still has that size. Returns its number, or 0.
int64_t sg_picture_copy(uint8_t *out, int w, int h);
