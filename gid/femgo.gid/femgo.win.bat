@ECHO OFF
rem Windows. GiD calls it with: %1 the project name, %2 the project folder, %3 the problemtype folder, from the project
rem folder; the files of the project are named from there, so that a path with accents or spaces is not read again.
rem OutputFile: %2\%1.log
rem ErrorFile: %2\%1.err

chcp 65001 >nul
cd /d "%~2" 2>nul
del "%~1.err" "%~1.post.res" "%~1.post.msh" 2>nul
echo femgo.win.bat in %CD%> "%~1.log"
if not exist "%~1.femgo-path" goto nopath
set /p FEMGO=<"%~1.femgo-path"
echo femgo: %FEMGO%>> "%~1.log"
if not exist "%FEMGO%" goto noprogram
"%FEMGO%" gid "%~1" >> "%~1.log" 2> "%~1.err"
if errorlevel 1 echo femgo.win.bat: femgo ended with an error>> "%~1.err"
exit /b

:nopath
echo femgo.win.bat: %CD%\%~1.femgo-path is missing: GiD did not write the calculation files> "%~1.err"
exit /b 1

:noprogram
echo femgo.win.bat: the program %FEMGO% does not exist: give its path in Calculation, femgo program> "%~1.err"
exit /b 1
