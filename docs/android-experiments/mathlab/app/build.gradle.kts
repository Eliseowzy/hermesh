plugins { id("com.android.application") }
android {
    namespace = "io.hermesh.mathlab"
    compileSdk = 36
    defaultConfig { applicationId = "io.hermesh.mathlab"; minSdk = 31; targetSdk = 36; versionCode = 1; versionName = "1"; ndk { abiFilters += "arm64-v8a" } }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
}
dependencies {
    implementation(project(":mathdisplaylib"))
    implementation("ru.noties:jlatexmath-android:0.2.0")
    implementation("ru.noties:jlatexmath-android-font-cyrillic:0.2.0")
    implementation("ru.noties:jlatexmath-android-font-greek:0.2.0")
}
