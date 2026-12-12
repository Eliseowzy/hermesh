// The Android app: pages (Compose), AppModel, the signer, notifications and Computer Control, over the core
// (libhermeshcore.so, built by scripts/build-core.sh) and the kit, sessions and her modules.
plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

val buildCore by tasks.registering(Exec::class) {
    description = "Builds libhermeshcore.so when a Go source is newer (the script checks)."
    commandLine(rootDir.resolve("scripts/build-core.sh"))
    environment("VERSION", project.findProperty("hermeshVersion") ?: "0.0.0-dev")
}

val fetchAndroidMath by tasks.registering(Exec::class) {
    description = "Fetches AndroidMath (math typeset as iOS's SwiftMath sets it) at its pinned commit, patched (the script checks)."
    commandLine(rootDir.resolve("scripts/fetch-androidmath.sh"))
}

/** iOS's code highlighter and diagram page, bundled by its scripts (each bundles again only when its sources change). */
val webAssets = layout.buildDirectory.dir("generated/webAssets")
val bundleWebAssets by tasks.registering(Exec::class) {
    description = "Bundles the code highlighter (Shiki) and the diagram page (Mermaid) as iOS does."
    val scripts = rootDir.resolve("../ios/scripts")
    commandLine("bash", "-c", "\"$0/build-highlighter.sh\" && \"$0/build-diagram.sh\"", scripts.path)
}
val syncWebAssets by tasks.registering(Sync::class) {
    dependsOn(bundleWebAssets)
    from(rootDir.resolve("../ios/build/Highlighter")) { into("Highlighter") }
    from(rootDir.resolve("../ios/build/Diagram")) { into("Diagram") }
    into(webAssets)
}

android {
    namespace = "io.hermesh.android"
    compileSdk = 37
    ndkVersion = "28.2.13676358"

    defaultConfig {
        applicationId = "io.hermesh.android"
        minSdk = 31
        targetSdk = 36
        versionCode = 1
        versionName = (project.findProperty("hermeshVersion") as String?) ?: "0.0.0-dev"
        ndk { abiFilters += "arm64-v8a" }
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        // Space-separated HTTPS console origins whose account page Delete Account opens; empty until verified ready
        // (iOS's HERMESH_ACCOUNT_DELETION_ORIGINS).
        val deletionOrigins = (project.findProperty("hermeshAccountDeletionOrigins") as String?) ?: System.getenv("HERMESH_ACCOUNT_DELETION_ORIGINS") ?: ""
        buildConfigField("String", "ACCOUNT_DELETION_ORIGINS", "\"" + deletionOrigins.replace("\"", "") + "\"")
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    externalNativeBuild { cmake { path = file("../native/CMakeLists.txt") } }

    sourceSets {
        getByName("main") {
            jniLibs.directories += rootDir.resolve("build/core/jniLibs").path
            assets.directories += webAssets.get().asFile.path
            java.directories += rootDir.resolve("build/androidmath/java").path
            kotlin.directories += rootDir.resolve("build/androidmath/java").path
            assets.directories += rootDir.resolve("build/androidmath/fonts").path
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    packaging { jniLibs { useLegacyPackaging = false } }

    buildTypes {
        debug {
            buildConfigField("boolean", "TEST_IDS", "true")
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            buildConfigField("boolean", "TEST_IDS", "false")
        }
        // The release build as users run it, for measuring (docs/android-performance.md): R8, no debugging, but
        // profileable from the shell, signed with the debug key and with test ids, so TestAndroidPerf can drive it.
        create("benchmark") {
            initWith(getByName("release"))
            signingConfig = signingConfigs.getByName("debug")
            matchingFallbacks += "release"
            buildConfigField("boolean", "TEST_IDS", "true")
        }
    }
}

kotlin {
    compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) }
}

tasks.named("preBuild") { dependsOn(buildCore, syncWebAssets, fetchAndroidMath) }
tasks.matching { it.name.startsWith("configureCMake") }.configureEach { dependsOn(fetchAndroidMath) }

dependencies {
    implementation(project(":kit"))
    implementation(project(":sessions"))
    implementation(project(":her"))

    implementation(platform("androidx.compose:compose-bom:2026.09.00"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.material:material-icons-extended:1.7.8")
    debugImplementation("androidx.compose.ui:ui-tooling")
    implementation("androidx.activity:activity-compose:1.13.0")
    implementation("androidx.lifecycle:lifecycle-process:2.10.0")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.10.0")
    implementation("androidx.biometric:biometric:1.4.0-alpha05")
    implementation("androidx.core:core-ktx:1.18.0")
    implementation("androidx.browser:browser:1.9.0")
    // Scanning a QR code (docs/android-plan.md §3): CameraX, and ML Kit's barcode model bundled in the app.
    implementation("androidx.camera:camera-camera2:1.7.0")
    implementation("androidx.camera:camera-lifecycle:1.7.0")
    implementation("androidx.camera:camera-view:1.7.0")
    implementation("com.google.mlkit:barcode-scanning:17.3.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.11.0")

    testImplementation(kotlin("test-junit"))
    androidTestImplementation(platform("androidx.compose:compose-bom:2026.09.00"))
    androidTestImplementation("androidx.compose.ui:ui-test-junit4")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
    androidTestImplementation("androidx.test.ext:junit:1.3.0")
    androidTestImplementation("androidx.test:runner:1.7.0")
}
