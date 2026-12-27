// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build unix

#include <pthread.h>
#include <stdint.h>
#include <unistd.h>
#include "libcgo.h"
#include "libcgo_unix.h"

// Platform-specific hooks.
void (*x_cgo_inittls)(void **tlsg, void **tlsbase) __attribute__((weak));
void (*x_cgo_threadentry_platform)(void) __attribute__((weak));

static void (*setg_gcc)(void*);

#if defined(__linux__) && defined(__aarch64__) && !defined(__ANDROID__)
#define OHOS_TLS_MAGIC1 ((uintptr_t)0x23581321345589ULL)
#define OHOS_TLS_MAGIC2 ((uintptr_t)0x5589e41d9b7c3aULL)

// ohos_inittls allocates a pthread TSD slot for g on HarmonyOS musl aarch64
// so that c-shared libraries contain zero initial-exec ELF TLS relocations
// (which HarmonyOS ld-musl rejects during dlopen).
static void
ohos_inittls(void **tlsg, void **tlsbase)
{
	pthread_key_t k;
	int err, pfd[2];
	intptr_t lo, i;

	if (tlsg == NULL || tlsbase == NULL) {
		fatalf("ohos_inittls: nil tlsg or tlsbase");
	}
	err = pthread_key_create(&k, NULL);
	if (err != 0) {
		fatalf("ohos_inittls: pthread_key_create failed: %d", err);
	}
	if (pipe(pfd) != 0) {
		fatalf("ohos_inittls: pipe failed");
	}
	pthread_setspecific(k, (void *)OHOS_TLS_MAGIC1);

	lo = ((intptr_t)pthread_self() - (intptr_t)tlsbase) / (intptr_t)sizeof(void *);
	if (lo > -128 || lo < -4096) {
		lo = -128;
	}
	for (i = lo; i <= 64; i++) {
		uintptr_t cand = 0, val = 0;
		if (i == 0) {
			continue;
		}
		if (write(pfd[1], (const void *)(tlsbase + i), sizeof(uintptr_t)) != (ssize_t)sizeof(uintptr_t)) {
			continue;
		}
		if (read(pfd[0], &cand, sizeof(uintptr_t)) != (ssize_t)sizeof(uintptr_t)) {
			continue;
		}
		if (cand < 0x10000 || (cand & (sizeof(void *) - 1)) != 0) {
			continue;
		}
		if (write(pfd[1], (const void *)((uintptr_t *)cand + (size_t)k), sizeof(uintptr_t)) != (ssize_t)sizeof(uintptr_t)) {
			continue;
		}
		if (read(pfd[0], &val, sizeof(uintptr_t)) != (ssize_t)sizeof(uintptr_t)) {
			continue;
		}
		if (val != OHOS_TLS_MAGIC1) {
			continue;
		}
		pthread_setspecific(k, (void *)OHOS_TLS_MAGIC2);
		if (((uintptr_t *)cand)[k] == OHOS_TLS_MAGIC2) {
			intptr_t tsd_off = i * (intptr_t)sizeof(void *);
			pthread_setspecific(k, NULL);
			close(pfd[0]);
			close(pfd[1]);
			tlsg[0] = (void *)((uintptr_t)k * sizeof(void *));
			__atomic_store_n(&tlsg[1], (void *)tsd_off, __ATOMIC_RELEASE);
			return;
		}
		pthread_setspecific(k, (void *)OHOS_TLS_MAGIC1);
	}
	close(pfd[0]);
	close(pfd[1]);
	fatalf("ohos_inittls: could not locate musl TSD pointer around TPIDR_EL0");
}
#endif

// _cgo_set_stacklo sets g->stacklo based on the stack size.
// This is common code called from x_cgo_init, which is itself
// called by rt0_go in the runtime package.
static void
_cgo_set_stacklo(G *g)
{
	uintptr bounds[2];

	x_cgo_getstackbound(bounds);

	g->stacklo = bounds[0];

	// Sanity check the results now, rather than getting a
	// morestack on g0 crash.
	if (g->stacklo >= g->stackhi) {
		fprintf(stderr, "runtime/cgo: bad stack bounds: lo=%p hi=%p\n", (void*)(g->stacklo), (void*)(g->stackhi));
		abort();
	}
}

void
x_cgo_init(G *g, void (*setg)(void*), void **tlsg, void **tlsbase)
{
	setg_gcc = setg;
	_cgo_set_stacklo(g);

	if (x_cgo_inittls) {
		x_cgo_inittls(tlsg, tlsbase);
#if defined(__linux__) && defined(__aarch64__) && !defined(__ANDROID__)
	} else {
		ohos_inittls(tlsg, tlsbase);
#endif
	}
}

void*
threadentry(void *v)
{
	ThreadStart ts;

	ts = *(ThreadStart*)v;
	_cgo_tsan_acquire();
	free(v);
	_cgo_tsan_release();

	if (x_cgo_threadentry_platform != NULL) {
		x_cgo_threadentry_platform();
	}

	crosscall1(ts.fn, setg_gcc, ts.g);
	return NULL;
}
