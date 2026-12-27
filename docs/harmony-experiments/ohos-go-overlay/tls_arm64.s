// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

#include "go_asm.h"
#include "go_tls.h"
#include "funcdata.h"
#include "textflag.h"
#include "tls_arm64.h"

TEXT runtime·load_g(SB),NOSPLIT,$0
#ifndef GOOS_darwin
#ifndef GOOS_openbsd
#ifndef GOOS_windows
	MOVB	runtime·iscgo(SB), R0
	CBZ	R0, nocgo
#endif
#endif
#endif

	MRS_TPIDR_R0
#ifdef TLS_ohos_musl
	MOVD	runtime·ohos_tls_g+8(SB), R27
	CBZ	R27, nilg
	MOVD	(R0)(R27), R0
	CBZ	R0, nilg
	MOVD	runtime·ohos_tls_g+0(SB), R27
	MOVD	(R0)(R27), g
	RET
nilg:
	MOVD	ZR, g
#else
#ifdef TLS_darwin
	// Darwin sometimes returns unaligned pointers
	AND	$0xfffffffffffffff8, R0
#endif
	MOVD	runtime·tls_g(SB), R27
	MOVD	(R0)(R27), g
#endif

nocgo:
	RET

TEXT runtime·save_g(SB),NOSPLIT,$0
#ifndef GOOS_darwin
#ifndef GOOS_openbsd
#ifndef GOOS_windows
	MOVB	runtime·iscgo(SB), R0
	CBZ	R0, nocgo
#endif
#endif
#endif

	MRS_TPIDR_R0
#ifdef TLS_ohos_musl
	MOVD	runtime·ohos_tls_g+8(SB), R27
	CBZ	R27, nocgo
	MOVD	(R0)(R27), R0
	CBZ	R0, nocgo
	MOVD	runtime·ohos_tls_g+0(SB), R27
	MOVD	g, (R0)(R27)
#else
#ifdef TLS_darwin
	// Darwin sometimes returns unaligned pointers
	AND	$0xfffffffffffffff8, R0
#endif
	MOVD	runtime·tls_g(SB), R27
	MOVD	g, (R0)(R27)
#endif

nocgo:
	RET

#ifdef TLSG_IS_VARIABLE
#ifdef TLS_ohos_musl
// slot 0 (+0): byte offset inside musl self->tsd (key * 8)
// slot 1 (+8): signed byte offset from TPIDR_EL0 to self->tsd
GLOBL runtime·ohos_tls_g+0(SB), NOPTR, $16
#else
#ifdef GOOS_android
// Use the free TLS_SLOT_APP slot #2 on Android Q.
// Earlier androids are set up in gcc_android.c.
DATA runtime·tls_g+0(SB)/8, $16
#endif
GLOBL runtime·tls_g+0(SB), NOPTR, $8
#endif
#else
GLOBL runtime·tls_g+0(SB), TLSBSS, $8
#endif
