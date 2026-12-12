package android.print;

import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;

// In this package because the two callbacks' constructors are package-private: the usual way to get
// a WebView's print output as a file without the print dialog.
public final class PdfPrint {
    public interface Done { void done(boolean ok, String why); }
    public static void print(PrintDocumentAdapter a, PrintAttributes attrs, ParcelFileDescriptor out, Done done) {
        a.onLayout(null, attrs, null, new PrintDocumentAdapter.LayoutResultCallback() {
            @Override public void onLayoutFinished(PrintDocumentInfo info, boolean changed) {
                a.onWrite(new PageRange[] {PageRange.ALL_PAGES}, out, new CancellationSignal(), new PrintDocumentAdapter.WriteResultCallback() {
                    @Override public void onWriteFinished(PageRange[] pages) { done.done(true, null); }
                    @Override public void onWriteFailed(CharSequence error) { done.done(false, String.valueOf(error)); }
                });
            }
            @Override public void onLayoutFailed(CharSequence error) { done.done(false, String.valueOf(error)); }
        }, null);
    }
}
