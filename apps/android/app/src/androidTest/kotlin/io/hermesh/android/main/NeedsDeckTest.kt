package io.hermesh.android.main

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotDisplayed
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeLeft
import androidx.test.ext.junit.runners.AndroidJUnit4
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.Themed
import io.hermesh.sessions.Need
import io.hermesh.sessions.teamState
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class NeedsDeckTest {
    @get:Rule val compose = createComposeRule()

    /** A request to connect comes while another card is up: it goes in front and stays; Next and a swipe step through both. */
    @Test fun aCardThatComesLaterCanBeInFront() {
        val pairing = Need.Pairing("AAAA-BBBB-CCCC")
        var needs by mutableStateOf<List<Need>>(listOf(Need.HerOff))
        var front by mutableStateOf<String?>(null)
        compose.setContent {
            CompositionLocalProvider(LocalModel provides AppModel.shared) {
                // In a page that scrolls, as on the overview: the cards take the height they need.
                Themed(dark = false) {
                    Column(Modifier.verticalScroll(rememberScrollState())) {
                        NeedsDeck(needs, teamState(emptyList(), requests = 0), null, front) { front = it }
                    }
                }
            }
        }
        compose.waitForIdle()

        fun shows(need: Need, place: String) {
            compose.waitForIdle()
            assertEquals(need.id, front)
            compose.onNodeWithTag("needs-place").assertTextEquals(place)
            val her = compose.onNodeWithTag("her-off")
            if (need == Need.HerOff) her.assertIsDisplayed() else her.assertIsNotDisplayed()
        }
        // As the overview does it: front follows the list, and what just came goes in front (deckFront, arrived).
        compose.runOnIdle { front = Need.HerOff.id }
        compose.runOnIdle { needs = listOf(pairing, Need.HerOff) }
        compose.runOnIdle { front = pairing.id }
        shows(pairing, "1 / 2")
        compose.onNodeWithTag("needs-next").performClick()
        shows(Need.HerOff, "2 / 2")
        compose.onNodeWithTag("needs-next").performClick()
        shows(pairing, "1 / 2")
        compose.onNodeWithTag("needs").performTouchInput { swipeLeft(startX = right * 0.8f, endX = right * 0.2f) }
        shows(Need.HerOff, "2 / 2")
    }
}
