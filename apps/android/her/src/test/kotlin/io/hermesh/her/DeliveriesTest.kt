package io.hermesh.her

import java.time.ZoneOffset
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// The cases her-client runs too (packages/her-client/testdata/deliveries.json), so the apps read the list of the
// files Her sent the same way.
class DeliveriesTest {
    private val shared = JSON.parse(repoFile("packages/her-client/testdata/deliveries.json").readBytes())
    private val page = HerDeliveries.of(shared["page"])!!
    private val now = herDate(shared["now"].string!!)!!
    private val zone = ZoneOffset.ofTotalSeconds(shared["offset_minutes"].int!! * 60)
    private fun file(name: String) = page.files.first { it.name == name }
    private fun named(groups: List<HerDeliveryGroup>) = groups.map { g -> g.files.map { it.name } }
    private fun expected(key: String) = shared[key].array!!
    private fun strings(j: JSON) = j.array!!.map { it.string!! }

    @Test fun theListGroupsByTheDayEachFileWasLastSentInLocalTime() {
        val groups = herDeliveryGroups(page.files, now, zone)
        assertEquals(expected("by_time").map { it["key"].string }, groups.map { it.day.raw })
        assertEquals(expected("by_time").map { strings(it["files"]) }, named(groups))
        val late = herDate("2026-11-15T16:05:00Z")!!
        assertEquals(HerDeliveryDay.YESTERDAY, herDeliveryDay(late, now, ZoneOffset.UTC))
        assertEquals(HerDeliveryDay.TODAY, herDeliveryDay(late, now, zone))
    }

    @Test fun picturesVideoAndAudioAreMediaTheRestAreDocuments() {
        val kinds = mapOf(
            "mov" to HerDeliveredFile.Kind.VIDEO, "m4a" to HerDeliveredFile.Kind.AUDIO, "png" to HerDeliveredFile.Kind.IMAGE,
            "pdf" to HerDeliveredFile.Kind.DOC, "go" to HerDeliveredFile.Kind.CODE, "zip" to HerDeliveredFile.Kind.OTHER,
        )
        for ((name, media) in shared["media"].obj!!) assertEquals(media.bool, kinds.getValue(name.substringAfterLast('.')).isMedia, name)
    }

    @Test fun aTabShowsOnlyItsKindWhateverHerAnswered() {
        val mixed = page.joined(HerDeliveries.of(shared["next_page"])!!)
        assertEquals(listOf("old.png"), mixed.only(media = true).files.map { it.name })
        assertTrue(mixed.only(media = false).files.none { it.kind.isMedia })
        assertEquals(mixed.files.size - 1, mixed.only(media = false).files.size)
        assertEquals(mixed, mixed.only(media = null))
    }

    @Test fun aFileIsNewWhileItsLatestSendIsAfterWhatTheOwnerSaw() {
        assertEquals(strings(shared["new"]), page.files.filter { it.isNew(page.seen) }.map { it.name })
        assertEquals(2, page.next)
        assertEquals(4, page.seen)
    }

    @Test fun aVersionIsReadFromItsCopyAndFromWhereTheFileIsWithoutOne() {
        for (c in expected("read")) {
            val f = file(c["file"].string!!)
            val read = f.file(f.versions[c["version"].int!!])
            assertEquals(c["path"].string, read.path)
            assertEquals(c["snapshot"].string, read.snapshot)
            assertEquals(c["snapshot"].string ?: c["path"].string, read.source)
        }
    }

    @Test fun aReplyToAFileQuotesItsMessageByItsNameAndHersWords() {
        for (c in expected("quotes")) {
            val f = file(c["file"].string!!)
            val q = c["quote"]
            assertEquals(HerReply(q["ref"].string!!, q["own"].bool!!, q["text"].string!!, q["partial"].bool!!), f.quote(f.versions[c["version"].int!!]))
        }
    }

    @Test fun pagesJoinInOrderAFileOnce() {
        val joined = page.joined(HerDeliveries.of(shared["next_page"])!!)
        assertEquals(strings(shared["joined"]), joined.files.map { it.name })
        assertNull(joined.next)
        val pic = joined.files.last()
        assertEquals(HerDeliveredFile.Kind.IMAGE, pic.kind)
        assertEquals(3, pic.latest?.width)
        assertNull(pic.latest?.snapshot)
    }

    @Test fun herRowSaysHowManyFilesAreNew() {
        val bot = HerBot.of(j("id" to "her", "new_deliveries" to 2, "deliveries_latest" to 9))!!
        assertEquals(2, bot.newDeliveries)
        assertEquals(9, bot.deliveriesLatest)
        assertEquals(0, HerBot.of(j("id" to "her"))!!.newDeliveries)
    }

    @Test fun theFilterListsTheSourcesByKindTheLatestFirstAndASearchKeepsThoseItNames() {
        val sources = HerDeliverySources.of(shared["sources"])!!
        assertEquals(2, sources.silent)
        for (c in expected("source_groups")) {
            val g = sources.groups(c["query"].string!!)
            assertEquals(c["conversation"].bool, g.conversation != null)
            assertEquals(strings(c["routines"]), g.routines.map { it.name ?: "" })
            assertEquals(strings(c["sessions"]), g.sessions.map { it.name ?: "" })
        }
        assertEquals(true, sources.source(HerSourceFilter.Routine("rtn_3"))?.gone)
        assertEquals(false, sources.source(HerSourceFilter.Routine("rtn_1"))?.gone)
    }

    @Test fun aSourceCountsTheFilesTheTabShows() {
        val sources = HerDeliverySources.of(shared["sources"])!!
        for (c in expected("source_counts")) {
            val s = sources.sources.first { it.name == c["name"].string }
            assertEquals(listOf(c["all"].int, c["media"].int, c["documents"].int), listOf(s.count(null), s.count(true), s.count(false)))
        }
    }

    @Test fun aFileCameFromASourceByItsLatestSend() {
        for (c in expected("from_source")) {
            val filter = HerSourceFilter.of(c["filter"])!!
            assertEquals(strings(c["files"]), page.files.filter { it.from(filter) }.map { it.name })
            assertEquals(filter, HerSourceFilter.of(filter.json))
        }
        assertFalse(page.files.isEmpty())
    }
}
