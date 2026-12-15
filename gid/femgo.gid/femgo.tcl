# The problemtype femgo of GiD: the finite elements of github.com/osi4iot/fem_go_lib.
#
# When GiD calculates, this writes in the folder of the project:
#   <project>.dat          the mesh and the groups of the conditions (read by gidmodel.ReadMesh)
#   <project>-tree.xml     the data tree
#   <project>.femgo-path   the femgo program, for femgo.unix.bat and femgo.win.bat
# and the .bat runs "femgo gid <folder>/<project>", which leaves <project>.post.msh and <project>.post.res.

proc GiD_Event_InitProblemtype { dir } {
    femgo::SetDir $dir
    GiD_RegisterEvent GiD_Event_AfterWriteCalculationFile femgo::AfterWriteCalculationFile PROBLEMTYPE femgo
    source [file join $dir femgo_post.tcl]
    GiD_RegisterEvent GiD_Event_InitGIDPostProcess femgo::post::Open PROBLEMTYPE femgo
    GiD_RegisterEvent GiD_Event_AfterLoadResults femgo::post::Loaded PROBLEMTYPE femgo
    GiD_RegisterEvent GiD_Event_EndGIDPostProcess femgo::post::Close PROBLEMTYPE femgo
    if { ![GidUtils::IsTkDisabled] } {
        GidUtils::OpenWindow CUSTOMLIB
    }
}

proc GiD_Event_EndProblemtype { } {
    GiD_UnRegisterEvents PROBLEMTYPE femgo
}

namespace eval femgo {
    variable dir ""
}

proc femgo::SetDir { d } {
    variable dir
    set dir $d
}

# Names are the names of the blockdata of a kind (material, section), for the lists of the tree.
proc femgo::Names { kind } {
    set root [customlib::GetBaseRoot]
    set names [list]
    foreach node [$root selectNodes [format_xpath {//blockdata[@n=%s]} $kind]] {
        lappend names [$node @name]
    }
    return [join $names ,]
}

# Value is the v of a value of a container of the tree.
proc femgo::Value { container name } {
    set root [customlib::GetBaseRoot]
    set node [$root selectNodes [format_xpath {//container[@n=%s]//value[@n=%s]} $container $name]]
    if { $node eq "" } {
        return ""
    }
    return [string trim [get_domnode_attribute [lindex $node 0] v]]
}

proc femgo::AfterWriteCalculationFile { filename errorflag } {
    if { ![info exists ::gid_groups_conds::doc] } {
        WarnWin [= "Error: data not OK"]
        return -cancel-
    }
    if { [catch { femgo::WriteCalculationFile $filename } msg] } {
        WarnWin [= "femgo cannot calculate this model: %s" $msg]
        return -cancel-
    }
    return ""
}

# Groups are the groups that conditions of the tree use.
proc femgo::Groups { } {
    set root [customlib::GetBaseRoot]
    set groups [list]
    foreach node [$root selectNodes {//condition/group}] {
        set name [$node @n]
        if { [lsearch -exact $groups $name] < 0 } {
            lappend groups $name
        }
    }
    return $groups
}

proc femgo::WriteCalculationFile { filename } {
    if { [GiD_Info Mesh NumElements] == 0 } {
        error [= "there is no mesh: generate it (Mesh ▸ Generate mesh)"]
    }
    set folder [file dirname $filename]
    set name [file rootname [file tail $filename]]

    # the mesh and the groups
    GiD_WriteCalculationFile init $filename
    GiD_WriteCalculationFile puts "femgo-gid 1"
    GiD_WriteCalculationFile puts "nodes"
    GiD_WriteCalculationFile coordinates "%d %.17g %.17g %.17g\n"
    GiD_WriteCalculationFile puts "end nodes"
    GiD_WriteCalculationFile puts "elements"
    foreach id [GiD_Mesh list element] {
        set data [GiD_Mesh get element $id]
        set nnode [lindex $data 2]
        GiD_WriteCalculationFile puts "$id [lindex $data 1] $nnode [lrange $data 3 [expr {2 + $nnode}]]"
    }
    GiD_WriteCalculationFile puts "end elements"
    foreach group [femgo::Groups] {
        if { ![GiD_Groups exists $group] } {
            continue
        }
        GiD_WriteCalculationFile puts "group [list $group]"
        GiD_WriteCalculationFile puts "nodes [GiD_EntitiesGroups get $group nodes]"
        GiD_WriteCalculationFile puts "elements [GiD_EntitiesGroups get $group elements]"
        GiD_WriteCalculationFile puts "end group"
    }
    GiD_WriteCalculationFile end

    # the data tree
    set f [open [file join $folder "$name-tree.xml"] w]
    fconfigure $f -encoding utf-8 -translation lf
    puts $f {<?xml version="1.0" encoding="utf-8"?>}
    puts $f [[customlib::GetBaseRoot] asXML]
    close $f

    # the program
    set program [femgo::Program]
    if { $::tcl_platform(platform) eq "windows" } {
        # the short name (8.3) has no accents nor spaces, which cmd might read in another code page
        catch { set program [file nativename [file attributes $program -shortname]] }
    }
    set f [open [file join $folder "$name.femgo-path"] w]
    fconfigure $f -encoding utf-8 -translation lf
    puts -nonewline $f $program
    close $f
}

# Program is the femgo that calculates: that of the tree; the one installed with the problemtype, in its folder exec
# (femgo-<system>-<machine>, as the zips of the releases bring it); or the one in the PATH or in the bin folder of Go.
proc femgo::Program { } {
    variable dir
    set program [femgo::Value run femgo]
    if { $program ne "" } {
        if { ![file executable $program] } {
            error [= "the femgo program %s of Calculation cannot be run" $program]
        }
        return [file nativename $program]
    }
    set machine [string map {x86_64 amd64 aarch64 arm64 arm64 arm64} $::tcl_platform(machine)]
    if { $::tcl_platform(platform) eq "windows" } {
        set candidate [file join $dir exec "femgo-windows-amd64.exe"]
    } else {
        set candidate [file join $dir exec "femgo-[string tolower $::tcl_platform(os)]-$machine"]
        # an unzip that lost the permissions
        if { [file isfile $candidate] && ![file executable $candidate] } {
            catch { file attributes $candidate -permissions u+x }
        }
    }
    if { [file executable $candidate] } {
        return [file nativename $candidate]
    }
    set exe femgo
    if { $::tcl_platform(platform) eq "windows" } {
        set exe femgo.exe
    }
    set found [auto_execok femgo]
    if { $found ne "" } {
        return [file nativename [lindex $found 0]]
    }
    set places [list]
    if { [info exists ::env(GOBIN)] && $::env(GOBIN) ne "" } {
        lappend places $::env(GOBIN)
    }
    if { [info exists ::env(GOPATH)] && $::env(GOPATH) ne "" } {
        foreach p [split $::env(GOPATH) [expr {$::tcl_platform(platform) eq "windows" ? ";" : ":"}]] {
            lappend places [file join $p bin]
        }
    }
    foreach home {USERPROFILE HOME} {
        if { [info exists ::env($home)] && $::env($home) ne "" } {
            lappend places [file join $::env($home) go bin]
        }
    }
    foreach p $places {
        set candidate [file join $p $exe]
        if { [file executable $candidate] } {
            return [file nativename $candidate]
        }
    }
    error [= "femgo was not found. Install the problemtype from the zip of your system in the releases of github.com/osi4iot/fem_go_lib, install femgo with Go (go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest) or give its path in Calculation ▸ femgo program"]
}
