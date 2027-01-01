#include <stdint.h>

// As those in pictures_android.h.
int sg_camera_size(int64_t seen, int *w, int *h);
int64_t sg_camera_copy(uint8_t *out, int w, int h);
