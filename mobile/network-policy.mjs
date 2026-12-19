import { readFileSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import assert from 'node:assert/strict'

// Capacitor regenerates android/. Keep the Android policy in a build-type overlay.
if (process.env.CAPACITOR_PLATFORM_NAME && process.env.CAPACITOR_PLATFORM_NAME !== 'android') process.exit(0)
const root = 'android/app/src'
const config = JSON.parse(readFileSync(join(root, 'main/assets/capacitor.config.json'), 'utf8'))
assert.deepEqual(config.server, { androidScheme: 'https', cleartext: false, allowNavigation: [] })
assert.equal(config.android.allowMixedContent, false)
// cap sync reuses existing launcher strings from the first cap add.
assert.equal(config.appName, 'Nisoo')
const labels = join(root, 'main/res/values/strings.xml')
let strings = readFileSync(labels, 'utf8')
for (const name of ['app_name', 'title_activity_main']) {
  const pattern = new RegExp(`(<string name="${name}">)[^<]*(</string>)`)
  assert.match(strings, pattern)
  strings = strings.replace(pattern, `$1${config.appName}$2`)
}
writeFileSync(labels, strings)

const release = join(root, 'release')
mkdirSync(join(release, 'res/xml'), { recursive: true })
writeFileSync(join(release, 'AndroidManifest.xml'), `<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    xmlns:tools="http://schemas.android.com/tools">
    <application android:allowBackup="false"
        tools:replace="android:allowBackup"
        android:usesCleartextTraffic="false"
        android:networkSecurityConfig="@xml/nisoo_network_security" />
</manifest>
`)
writeFileSync(join(release, 'res/xml/nisoo_network_security.xml'), `<network-security-config>
    <base-config cleartextTrafficPermitted="false" />
</network-security-config>
`)

// Override Capacitor's generated 1.0/1 defaults using the repository release version
// and enable R8 code/resource shrinking for release builds.
const version = readFileSync('../VERSION', 'utf8').trim()
assert.match(version, /^\d+\.\d{1,2}\.\d{1,2}$/)
const [major, minor, patch] = version.split('.').map(Number)
const appBuild = 'android/app/build.gradle'
let gradle = readFileSync(appBuild, 'utf8')
assert.match(gradle, /^\s*versionCode \d+\s*$/m)
assert.match(gradle, /^\s*versionName "[^"]+"\s*$/m)
gradle = gradle
  .replace(/versionCode \d+/, `versionCode ${major * 10000 + minor * 100 + patch}`)
  .replace(/versionName "[^"]+"/, `versionName "${version}"`)
  .replace(
    /release\s*\{[\s\S]*?proguardFiles[^\n]*\n\s*\}/,
    `release {\n            minifyEnabled true\n            shrinkResources true\n            proguardFiles getDefaultProguardFile('proguard-android-optimize.txt'), 'proguard-rules.pro'\n        }`
  )
writeFileSync(appBuild, gradle)

// Ensure Capacitor WebView bridge classes and JS interfaces survive R8 minification.
const proguardPath = 'android/app/proguard-rules.pro'
const keepMarker = '# Nisoo Capacitor R8 keep rules'
const existingProguard = readFileSync(proguardPath, 'utf8')
if (!existingProguard.includes(keepMarker)) {
  writeFileSync(proguardPath, `${existingProguard.trimEnd()}\n\n${keepMarker}
-keep class com.getcapacitor.** { *; }
-keep class com.nisoo.companion.** { *; }
-keepclassmembers class * {
    @android.webkit.JavascriptInterface <methods>;
}
-keepattributes JavascriptInterface,Annotation,Signature,InnerClasses,EnclosingMethod
`)
}

// Enable Gradle parallel execution and build cache for faster Android builds.
const gradlePropsPath = 'android/gradle.properties'
let gradleProps = readFileSync(gradlePropsPath, 'utf8')
if (/^#\s*org\.gradle\.parallel=true/m.test(gradleProps)) {
  gradleProps = gradleProps.replace(/^#\s*org\.gradle\.parallel=true/m, 'org.gradle.parallel=true')
} else if (!/^org\.gradle\.parallel=/m.test(gradleProps)) {
  gradleProps = `${gradleProps.trimEnd()}\norg.gradle.parallel=true\n`
}
if (!/^org\.gradle\.caching=/m.test(gradleProps)) {
  gradleProps = `${gradleProps.trimEnd()}\norg.gradle.caching=true\n`
}
writeFileSync(gradlePropsPath, gradleProps)
