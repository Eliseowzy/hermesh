package io.hermesh.netlab;
final class Native { static { System.loadLibrary("netlab"); } static native byte[] run(byte[] arg); }
