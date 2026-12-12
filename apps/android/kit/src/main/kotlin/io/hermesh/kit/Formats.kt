package io.hermesh.kit

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

/** Dates as iOS's `formatted(date:time:)` shows them, in the app's language. */
object Formats {
    /**
     * A number with a fixed count of decimals as Swift's `String(format: "%.1f")` writes it: from the double's exact
     * value, ties to even (1.25 → "1.2"), where Java's formatter rounds ties up.
     */
    fun fixed(d: Double, digits: Int): String =
        java.math.BigDecimal(d).setScale(digits, java.math.RoundingMode.HALF_EVEN).toPlainString()

    val locale: Locale get() = Locale.forLanguageTag(if (Strings.language == "zh-Hans") "zh-CN" else Strings.language)

    /** `.abbreviated` date with `.shortened` time: "Dec 8, 2026, 3:05 PM". */
    fun dateTime(epochSeconds: Long, zone: ZoneId = ZoneId.systemDefault()): String =
        DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).withLocale(locale).withZone(zone).format(Instant.ofEpochSecond(epochSeconds))

    /** `.dateTime.month(.abbreviated).day()`: "Oct 3", "3. Okt.", "10月3日", "10월 3일". */
    fun monthDay(d: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
        val pattern = when (Strings.language) {
            "de" -> "d. MMM"
            "ja", "zh-Hans" -> "M月d日"
            "ko" -> "MMM d일"
            else -> "MMM d"
        }
        return DateTimeFormatter.ofPattern(pattern, locale).withZone(zone).format(d)
    }

    /** `.dateTime.weekday(.abbreviated)`: "Mon", "Mo.", "月", "월", "周一". */
    fun weekday(d: Instant, zone: ZoneId = ZoneId.systemDefault()): String =
        DateTimeFormatter.ofPattern("EEE", locale).withZone(zone).format(d)

    /** `.abbreviated` date alone: "Dec 8, 2026". */
    fun date(epochSeconds: Long, zone: ZoneId = ZoneId.systemDefault()): String =
        DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).withZone(zone).format(Instant.ofEpochSecond(epochSeconds))
}
