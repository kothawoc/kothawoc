#include <stdint.h>

typedef struct camera camera;

// camera_open makes a camera for other programs, with pictures of a fixed size. fd is
// a connection to PipeWire, which it takes over, or -1 for the usual one.
camera *camera_open(int fd, const char *name, const char *title, int w, int h);
// camera_show sets its picture, of w*h*2 bytes in YUY2.
void camera_show(camera *c, const uint8_t *pix);
// camera_state returns -1 if it is over, 1 if a program looks, or 0.
int camera_state(camera *c);
void camera_close(camera *c);
// camera_convert puts a picture of 4 bytes a pixel (blue first) into the middle of out.
void camera_convert(const uint8_t *in, int iw, int ih, int stride, uint8_t *out, int w, int h);
