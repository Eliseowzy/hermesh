// Pure Kotlin, no Android: runs its tests on the JVM.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper

plugins {
    id("org.jetbrains.kotlin.jvm")
}

kotlin {
    compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) }
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

dependencies {
    api(project(":proto"))
    api("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.11.0")
    api("org.jetbrains.kotlinx:kotlinx-serialization-json:1.11.0")
    testImplementation(kotlin("test"))
    // Android's ICU, where the tests run on the JVM (Compare.kt).
    testImplementation("com.ibm.icu:icu4j:77.1")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.11.0")
}

tasks.test { useJUnitPlatform() }

// The app's text in each language, keyed by its English as iOS keys it: made at build time from the iOS string
// catalogs and the HermeshKit modules' tables, so there is one copy of every string (Strings.kt reads it). iOS looks a
// string up in its own bundle (the app's catalog, the notification extension's, or a HermeshKit module's), and the same
// English is worded differently in some of them, so each bundle keeps its own table: io/hermesh/strings/<bundle>/<lang>.json.
val repo = rootDir.resolve("../..")
val catalogs = mapOf(
    "app" to repo.resolve("apps/ios/Hermesh/Localizable.xcstrings"),
    "notifications" to repo.resolve("apps/ios/HermeshNotifications/Localizable.xcstrings"),
)
val stringFiles = fileTree(repo.resolve("packages/HermeshKit/Sources")) { include("*/Resources/*.lproj/Localizable.strings") }
val androidStrings = file("src/main/strings/android.json")
val stringsOut = layout.buildDirectory.dir("generated/strings")

val generateStrings by tasks.registering {
    inputs.files(catalogs.values, stringFiles, androidStrings)
    outputs.dir(stringsOut)
    doLast {
        val out = stringsOut.get().asFile.resolve("io/hermesh/strings")
        out.deleteRecursively()
        // bundle → language → key → a string, or a map of plural forms ("one", "other").
        val bundles = sortedMapOf<String, MutableMap<String, MutableMap<String, Any>>>()
        fun put(bundle: String, lang: String, key: String, value: Any) {
            if (lang == "en" && value == key) return
            bundles.getOrPut(bundle) { sortedMapOf() }.getOrPut(lang) { sortedMapOf() }.putIfAbsent(key, value)
        }
        val slurper = JsonSlurper()
        for ((bundle, f) in catalogs) {
            @Suppress("UNCHECKED_CAST")
            val strings = (slurper.parse(f) as Map<String, Any?>)["strings"] as Map<String, Map<String, Any?>>
            for ((key, entry) in strings) {
                @Suppress("UNCHECKED_CAST")
                val locs = entry["localizations"] as? Map<String, Map<String, Any?>> ?: continue
                for ((lang, loc) in locs) {
                    @Suppress("UNCHECKED_CAST")
                    val unit = loc["stringUnit"] as? Map<String, Any?>
                    @Suppress("UNCHECKED_CAST")
                    val plural = (loc["variations"] as? Map<String, Any?>)?.get("plural") as? Map<String, Map<String, Map<String, Any?>>>
                    when {
                        unit != null -> put(bundle, lang, key, unit["value"] as String)
                        plural != null -> put(bundle, lang, key, plural.mapValues { it.value["stringUnit"]!!["value"] as String }.toSortedMap())
                    }
                }
            }
        }
        val line = Regex("""^\s*"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)"\s*;""")
        fun unescape(s: String) = s.replace("\\\"", "\"").replace("\\n", "\n").replace("\\\\", "\\")
        for (f in stringFiles.files.sortedBy { it.path }) {
            val lang = f.parentFile.name.removeSuffix(".lproj")
            val bundle = f.parentFile.parentFile.parentFile.name
            f.readLines().forEach { l -> line.find(l)?.let { put(bundle, lang, unescape(it.groupValues[1]), unescape(it.groupValues[2])) } }
        }
        // Android's words where iOS names the iPhone: every language's word for phone, in the same grammar (German
        // "Telefon" is neuter like "iPhone"; Korean "휴대폰" ends in ㄴ like "아이폰", so its particles stay right).
        fun phone(lang: String, s: String): String = when (lang) {
            "en" -> s.replace(Regex("(^|· )iPhone"), "$1Phone").replace("an iPhone", "a phone").replace("iPhone", "phone")
            "de" -> s.replace("iPhone", "Telefon")
            "ja" -> s.replace("iPhone", "スマートフォン")
            "ko" -> s.replace("iPhone", "휴대폰")
            "zh-Hans" -> s.replace(Regex("这台 iPhone ?"), "这部手机").replace(Regex(" ?iPhone ?"), "手机")
            else -> s
        }
        @Suppress("UNCHECKED_CAST")
        val overrides = slurper.parse(androidStrings) as Map<String, Any?>
        for ((_, tables) in bundles) {
            val keys = tables.values.flatMap { it.keys }.toSet()
            for (lang in listOf("en") + tables.keys.filter { it != "en" }) {
                val table = tables.getOrPut(lang) { sortedMapOf() }
                for (key in keys.filter { "iPhone" in it }) {
                    val value = table[key] ?: if (lang == "en") key else continue
                    table[key] = if (value is String) phone(lang, value) else (value as Map<*, *>).mapValues { phone(lang, it.value as String) }
                }
            }
            // Android's own wording, the same in every bundle.
            for ((key, byLang) in overrides) {
                if (byLang !is Map<*, *>) continue
                for ((lang, value) in byLang) tables.getOrPut(lang as String) { sortedMapOf() }[key] = value as String
            }
        }
        for ((bundle, tables) in bundles) {
            out.resolve(bundle).mkdirs()
            for ((lang, table) in tables) out.resolve("$bundle/$lang.json").writeText(JsonOutput.toJson(table))
        }
    }
}

sourceSets { main { resources.srcDir(generateStrings.map { stringsOut.get() }) } }
