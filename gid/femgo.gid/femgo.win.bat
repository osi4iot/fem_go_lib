@ECHO OFF
rem GiD runs this file on Windows with its own interpreter of .bat files (scripts/command.tcl of GiD), not with cmd.exe:
rem it knows few commands, and none of cmd.exe for reading a file, so the work is done in Tcl (the command tcl runs the
rem rest of the file). Its arguments, in rargv: this file, the project name, the project folder, the problemtype folder.
rem OutputFile: %2\%1.log
rem ErrorFile: %2\%1.err
tcl
set femgoName [lindex $::rargv 1]
set femgoBase [file join [lindex $::rargv 2] $femgoName]
foreach femgoExt {.err .post.res .post.msh .summary} {
    file delete -force $femgoBase$femgoExt
}
proc femgoFail { text } {
    global femgoBase
    set f [open $femgoBase.err a]
    fconfigure $f -encoding utf-8
    puts $f "femgo.win.bat: $text"
    close $f
    exit 1
}
set femgoLog [open $femgoBase.log w]
fconfigure $femgoLog -encoding utf-8
puts $femgoLog "femgo.win.bat in [file nativename [lindex $::rargv 2]]"
if { [catch {
    set f [open $femgoBase.femgo-path r]
    fconfigure $f -encoding utf-8
    set femgoProgram [string trim [read $f]]
    close $f
}] } {
    close $femgoLog
    femgoFail "[file nativename $femgoBase.femgo-path] is missing: GiD did not write the calculation files"
}
puts $femgoLog "femgo: $femgoProgram"
close $femgoLog
if { ![file exists $femgoProgram] } {
    femgoFail "the program $femgoProgram does not exist: give its path in Calculation, femgo program"
}
if { [catch { exec $femgoProgram gid $femgoBase >> $femgoBase.log 2>> $femgoBase.err } femgoError] } {
    if { [lindex $::errorCode 0] ne "CHILDSTATUS" } {
        femgoFail "femgo could not be run: $femgoError"
    }
    exit 1
}
exit 0
