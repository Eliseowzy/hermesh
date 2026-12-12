package io.hermesh.corelab;

public final class Core {
    static native String start(String dataDir);
    static native void resume();
    static native void pause();
    static native void networkChanged();
    static native void pathChanged();
    static native void setCellular(int cellularOnly);
    static native byte[] unary(String method, byte[] request, int timeoutMs);
    static native long streamOpen(String method, byte[] request);
    static native byte[] streamNext(long id);
    static native void streamClose(long id);
}
