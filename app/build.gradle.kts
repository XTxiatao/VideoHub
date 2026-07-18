plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

fun String.asBuildConfigString(): String =
    "\"" + replace("\\", "\\\\").replace("\"", "\\\"") + "\""

fun localAListSecret(name: String, defaultValue: String = "", fallbackFile: String? = null): String {
    val propertyValue = (findProperty(name) as? String)?.trim().orEmpty()
    if (propertyValue.isNotBlank()) return propertyValue
    val environmentValue = System.getenv(name)?.trim().orEmpty()
    if (environmentValue.isNotBlank()) return environmentValue
    val fallback = fallbackFile?.let { file(it) }
    if (fallback != null && fallback.isFile) return fallback.readText().trim()
    return defaultValue
}

val alistUsername = localAListSecret("ALIST_USERNAME", defaultValue = "admin")
val alistPassword = localAListSecret(
    "ALIST_PASSWORD",
    fallbackFile = "${System.getProperty("user.home")}/.config/alist/.admin_password",
)

android {
    namespace = "com.focuslock.videohub"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.focuslock.videohub"
        minSdk = 23
        targetSdk = 35
        versionCode = 1
        versionName = "0.1.0"
        buildConfigField("String", "ALIST_USERNAME", alistUsername.asBuildConfigString())
        buildConfigField("String", "ALIST_PASSWORD", alistPassword.asBuildConfigString())
    }

    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }
}

dependencies {
    implementation("androidx.core:core-ktx:1.12.0")
    implementation("androidx.recyclerview:recyclerview:1.3.2")
    implementation("androidx.media3:media3-exoplayer:1.3.1")
    implementation("androidx.media3:media3-ui:1.3.1")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.json:json:20240303")
}
