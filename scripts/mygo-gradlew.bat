@echo off
setlocal
set "GRADLE_JAVA=java.exe"
if defined JAVA_HOME set "GRADLE_JAVA=%JAVA_HOME%\bin\java.exe"
"%GRADLE_JAVA%" -classpath "%~dp0gradle\wrapper\gradle-wrapper.jar" org.gradle.wrapper.GradleWrapperMain %*
exit /b %ERRORLEVEL%
