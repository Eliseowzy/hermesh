package io.hermesh.kit

/** Plain geometry for the logic shared with iOS (CGPoint, CGSize, CGRect there). */
data class Pt(val x: Double, val y: Double) {
    companion object { val Zero = Pt(0.0, 0.0) }
}

data class Sz(val width: Double, val height: Double) {
    companion object { val Zero = Sz(0.0, 0.0) }
}

data class Rect(val x: Double, val y: Double, val width: Double, val height: Double) {
    val minX get() = x
    val minY get() = y
    val maxX get() = x + width
    val maxY get() = y + height
    val midX get() = x + width / 2
    val midY get() = y + height / 2

    companion object {
        val Zero = Rect(0.0, 0.0, 0.0, 0.0)
        fun of(size: Sz) = Rect(0.0, 0.0, size.width, size.height)
    }
}
