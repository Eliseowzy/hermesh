package android.print

import android.os.CancellationSignal
import android.os.ParcelFileDescriptor

/**
 * A WebView's print output as a PDF file, without the print dialog (Diagram.kt). In this package because the two
 * callbacks' constructors are package-private (docs/android-plan.md §15.5 R4).
 */
object PdfPrint {
    fun print(adapter: PrintDocumentAdapter, attributes: PrintAttributes, out: ParcelFileDescriptor, done: (Boolean) -> Unit) {
        adapter.onLayout(
            null, attributes, null,
            object : PrintDocumentAdapter.LayoutResultCallback() {
                override fun onLayoutFinished(info: PrintDocumentInfo?, changed: Boolean) {
                    adapter.onWrite(
                        arrayOf(PageRange.ALL_PAGES), out, CancellationSignal(),
                        object : PrintDocumentAdapter.WriteResultCallback() {
                            override fun onWriteFinished(pages: Array<out PageRange>?) = done(true)
                            override fun onWriteFailed(error: CharSequence?) = done(false)
                        },
                    )
                }

                override fun onLayoutFailed(error: CharSequence?) = done(false)
            },
            null,
        )
    }
}
