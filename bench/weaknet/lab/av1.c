#include "av1.h"
#include <dav1d/dav1d.h>
#include <stdlib.h>
#include <string.h>
#include <svt-av1/EbSvtAv1Enc.h>

struct av1enc {
    EbComponentType *h;
    EbSvtAv1EncConfiguration cfg;
    int64_t pts;
    uint8_t *buf;
    size_t cap;
};

static void quiet(void *ctx, SvtAv1LogLevel level, const char *tag, const char *fmt, va_list args) {}

av1enc *av1enc_new(int width, int height, int preset) {
    av1enc *e = calloc(1, sizeof *e);
    svt_av1_set_log_callback(quiet, NULL);
    if (svt_av1_enc_init_handle(&e->h, &e->cfg) != EB_ErrorNone) return NULL;
    e->cfg.enc_mode = preset;
    e->cfg.source_width = width;
    e->cfg.source_height = height;
    e->cfg.frame_rate_numerator = 30;
    e->cfg.frame_rate_denominator = 1;
    e->cfg.encoder_bit_depth = 8;
    e->cfg.pred_structure = LOW_DELAY;
    e->cfg.rtc = 1;
    e->cfg.intra_period_length = -1;
    e->cfg.force_key_frames = 1;
    e->cfg.look_ahead_distance = 0;
    e->cfg.rate_control_mode = 0;
    e->cfg.aq_mode = 0;
    e->cfg.use_qp_file = 1;
    e->cfg.qp = 50;
    e->cfg.screen_content_mode = 1;
    e->cfg.level_of_parallelism = 3;
    if (svt_av1_enc_set_parameter(e->h, &e->cfg) != EB_ErrorNone || svt_av1_enc_init(e->h) != EB_ErrorNone) return NULL;
    return e;
}

long av1enc_encode(av1enc *e, uint8_t *y, uint8_t *u, uint8_t *v, int qp, int key, const uint8_t **out) {
    int w = e->cfg.source_width, h = e->cfg.source_height;
    EbSvtIOFormat io = {.luma = y, .cb = u, .cr = v, .y_stride = w, .cb_stride = w / 2, .cr_stride = w / 2};
    EbBufferHeaderType in = {.size = sizeof in, .p_buffer = (uint8_t *)&io, .n_filled_len = w * h * 3 / 2, .pts = e->pts++, .qp = qp,
                             .pic_type = key ? EB_AV1_KEY_PICTURE : EB_AV1_INVALID_PICTURE};
    if (svt_av1_enc_send_picture(e->h, &in) != EB_ErrorNone) return -1;
    EbBufferHeaderType *p = NULL;
    if (svt_av1_enc_get_packet(e->h, &p, 1) != EB_ErrorNone || !p) return -2;
    size_t n = p->n_filled_len;
    if (n > e->cap) e->buf = realloc(e->buf, e->cap = n * 2);
    memcpy(e->buf, p->p_buffer, n);
    svt_av1_enc_release_out_buffer(&p);
    *out = e->buf;
    return (long)n;
}

struct av1dec { Dav1dContext *c; };

av1dec *av1dec_new(void) {
    av1dec *d = calloc(1, sizeof *d);
    Dav1dSettings s;
    dav1d_default_settings(&s);
    s.max_frame_delay = 1;
    s.n_threads = 2;
    return dav1d_open(&d->c, &s) == 0 ? d : NULL;
}

int av1dec_decode(av1dec *d, const uint8_t *data, size_t size, uint8_t *i420, int width, int height) {
    Dav1dData in = {0};
    memcpy(dav1d_data_create(&in, size), data, size);
    while (in.sz > 0) if (dav1d_send_data(d->c, &in) < 0) return -1;
    Dav1dPicture p = {0};
    if (dav1d_get_picture(d->c, &p) < 0) return -2;
    uint8_t *o = i420;
    for (int i = 0; i < 3; i++) {
        int w = i ? width / 2 : width, h = i ? height / 2 : height;
        for (int r = 0; r < h; r++, o += w) memcpy(o, (uint8_t *)p.data[i] + r * p.stride[i > 0], w);
    }
    dav1d_picture_unref(&p);
    return 0;
}
