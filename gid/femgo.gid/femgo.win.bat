@ECHO OFF
rem Windows. GiD calls it with: %1 the project name, %2 the project folder, %3 the problemtype folder.
rem OutputFile: %2\%1.log
rem ErrorFile: %2\%1.err

del "%~2\%~1.err" "%~2\%~1.post.res" "%~2\%~1.post.msh" 2>nul
set /p FEMGO=<"%~2\%~1.femgo-path"
"%FEMGO%" gid "%~2\%~1" > "%~2\%~1.log" 2> "%~2\%~1.err"
