plugins {
    id("com.android.application") version "9.4.1" apply false
    id("org.jetbrains.kotlin.jvm") version "2.4.20" apply false
    id("org.jetbrains.kotlin.plugin.compose") version "2.4.20" apply false
    id("org.jetbrains.kotlin.plugin.serialization") version "2.4.20" apply false
    id("com.google.protobuf") version "0.9.5" apply false
    id("org.jlleitschuh.gradle.ktlint") version "15.0.0" apply false
    id("dev.detekt") version "2.0.0-alpha.7" apply false
}

// Kotlin style and static checks for every module but the generated protocol code (make lint-android).
subprojects {
    if (name == "proto") return@subprojects
    apply(plugin = "org.jlleitschuh.gradle.ktlint")
    apply(plugin = "dev.detekt")
    extensions.configure<dev.detekt.gradle.extensions.DetektExtension> {
        buildUponDefaultConfig.set(true)
        config.setFrom(rootProject.file("config/detekt.yml"))
        baseline.set(file("detekt-baseline.xml"))
    }
}
