allprojects {
    repositories {
        google()
        mavenCentral()
    }
}

val newBuildDir: Directory =
    rootProject.layout.buildDirectory
        .dir("../../build")
        .get()
rootProject.layout.buildDirectory.value(newBuildDir)

subprojects {
    val newSubprojectBuildDir: Directory = newBuildDir.dir(project.name)
    project.layout.buildDirectory.value(newSubprojectBuildDir)
}
subprojects {
    project.evaluationDependsOn(":app")
    // Align older plugin compileSdk with :app so AAR metadata checks pass against newer transitive plugins.
    plugins.withId("com.android.library") {
        extensions.findByType(com.android.build.api.variant.LibraryAndroidComponentsExtension::class.java)
            ?.finalizeDsl { library ->
                val appCompileSdk = rootProject.project(":app").extensions
                    .findByType(com.android.build.api.dsl.ApplicationExtension::class.java)
                    ?.compileSdk
                val targetCompileSdk = maxOf(appCompileSdk ?: 36, 36)
                if ((library.compileSdk ?: 0) < targetCompileSdk) {
                    library.compileSdk = targetCompileSdk
                }
            }
    }
}

tasks.register<Delete>("clean") {
    delete(rootProject.layout.buildDirectory)
}
