plugins { id("com.android.application") }
android {
    namespace = "io.hermesh.vpnlab"
    compileSdk = 36
    defaultConfig { applicationId = "io.hermesh.vpnlab"; minSdk = 31; targetSdk = 36; versionCode = 1; versionName = "1" }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
}
