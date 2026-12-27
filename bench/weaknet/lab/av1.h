// AV1 a picture at a time: SVT-AV1 in its real-time mode, the quality of each picture chosen by the caller, and dav1d.
#include <stddef.h>
#include <stdint.h>
typedef struct av1enc av1enc;
typedef struct av1dec av1dec;
av1enc *av1enc_new(int width, int height, int preset);
// Encodes one I420 picture (tight planes) at qp 1..63; returns its size, the bytes in *out until the next call; <0: failed.
long av1enc_encode(av1enc *e, uint8_t *y, uint8_t *u, uint8_t *v, int qp, int key, const uint8_t **out);
av1dec *av1dec_new(void);
// Decodes one picture into tight I420 planes; 0 when there is one.
int av1dec_decode(av1dec *d, const uint8_t *data, size_t size, uint8_t *i420, int width, int height);
