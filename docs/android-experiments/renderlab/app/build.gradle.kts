plugins { id("com.android.application") }
android {
    namespace = "io.hermesh.renderlab"
    compileSdk = 36
    defaultConfig { applicationId = "io.hermesh.renderlab"; minSdk = 31; targetSdk = 36; versionCode = 1; versionName = "1" }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    androidResources { noCompress += "json" }
}
dependencies { implementation("androidx.javascriptengine:javascriptengine:1.0.0") }
