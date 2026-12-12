package io.hermesh.android

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.core.view.WindowCompat
import io.hermesh.android.main.RootView
import io.hermesh.android.ui.HermeshTheme
import io.hermesh.android.ui.colors
import java.net.URI

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        // Test runs pass the iOS launch arguments as one extra ("-HermeshTestApprove ..."); release builds take none.
        if (BuildConfig.DEBUG) intent.getStringExtra("args")?.let { LaunchArgs.args = it.split(" ").filter(String::isNotEmpty) }
        opened(intent)
        val model = AppModel.shared
        setContent {
            LaunchedEffect(Unit) { model.start() }
            // The first run is in ink, whatever the appearance.
            HermeshTheme(forceDark = model.phase != AppModel.Phase.Ready) {
                // The status and navigation bars' icons, light on a dark page.
                val dark = colors.dark
                val view = LocalView.current
                SideEffect {
                    WindowCompat.getInsetsController(window, view).run {
                        isAppearanceLightStatusBars = !dark
                        isAppearanceLightNavigationBars = !dark
                    }
                }
                // Debug builds name their elements by iOS's accessibility identifiers for uiautomator (e2e/android_test.go).
                Box(if (BuildConfig.TEST_IDS) Modifier.semantics { testTagsAsResourceId = true } else Modifier) {
                    CompositionLocalProvider(LocalModel provides model) {
                        if (BuildConfig.DEBUG && LaunchArgs.has("-HerDemoMarkdown")) io.hermesh.android.session.MarkdownGallery()
                        else RootView()
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        opened(intent)
    }

    /** A hermesh:// or https link the app was opened with. */
    private fun opened(intent: Intent) {
        val data = intent.data?.toString() ?: return
        runCatching { URI(data) }.getOrNull()?.let { AppModel.shared.open(it) }
    }
}
