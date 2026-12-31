#include <stdint.h>

typedef struct cast cast;

// cast_open takes over fd.
cast *cast_open(int fd, uint32_t node);
// cast_size returns the number of the newest picture and its size, or -1 if there
// will be no more.
int64_t cast_size(cast *c, int *w, int *h);
// cast_copy copies it, if it still has that size.
int64_t cast_copy(cast *c, uint8_t *out, int w, int h);
void cast_close(cast *c);
