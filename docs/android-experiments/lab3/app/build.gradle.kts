plugins { id("com.android.application") }
android {
    namespace = "io.hermesh.lab3"
    compileSdk = 36
    defaultConfig { applicationId = "io.hermesh.lab3"; minSdk = 31; targetSdk = 36; versionCode = 1; versionName = "1"; ndk { abiFilters += "arm64-v8a" } }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    packaging { jniLibs { useLegacyPackaging = false } }
}
dependencies { implementation(fileTree("libs") { include("*.jar") }) }
