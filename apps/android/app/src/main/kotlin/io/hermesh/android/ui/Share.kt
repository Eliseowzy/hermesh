package io.hermesh.android.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import io.hermesh.android.AppModel
import io.hermesh.kit.L

/**
 * Copies text. From Android 13 the system shows what was copied, so the app's own "Copied" only shows before it
 * (docs/android-plan.md §9.2).
 */
fun copyText(context: Context, text: String, model: AppModel) {
    (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(ClipData.newPlainText("Hermesh", text))
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) model.show(L("Copied"))
}

/** The system share panel, for text or a link. */
fun shareText(context: Context, text: String) {
    val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text)
    context.startActivity(Intent.createChooser(send, null).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

/** The system share panel, for a file the app made in its cache's shared folder (shared_files.xml). */
fun shareFile(context: Context, file: java.io.File, type: String) {
    val uri = androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".files", file)
    val send = Intent(Intent.ACTION_SEND).setType(type).putExtra(Intent.EXTRA_STREAM, uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    context.startActivity(Intent.createChooser(send, null).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

/**
 * Opens a file the app made in its cache's shared folder in the app that shows its kind (iOS's Quick Look), or, with
 * none, the share panel to save or send it.
 */
fun previewFile(context: Context, file: java.io.File, type: String) {
    val uri = androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".files", file)
    val mime = type.ifEmpty {
        android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(file.extension.lowercase()) ?: "application/octet-stream"
    }
    val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    try {
        context.startActivity(view)
    } catch (_: android.content.ActivityNotFoundException) {
        shareFile(context, file, mime)
    }
}
