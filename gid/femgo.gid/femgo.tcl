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
    GiD_RegisterEvent GiD_Event_BeforeMeshGeneration femgo::BeforeMeshGeneration PROBLEMTYPE femgo
    source [file join $dir femgo_post.tcl]
    GiD_RegisterEvent GiD_Event_InitGIDPostProcess femgo::post::Open PROBLEMTYPE femgo
    GiD_RegisterEvent GiD_Event_AfterLoadResults femgo::post::Loaded PROBLEMTYPE femgo
    GiD_RegisterEvent GiD_Event_EndGIDPostProcess femgo::post::Close PROBLEMTYPE femgo
    if { ![GidUtils::IsTkDisabled] } {
        GidUtils::OpenWindow CUSTOMLIB
    }
}

# A project keeps its own copy of the data tree: one saved with another version of the problemtype (or before it said
# its version) is brought to the tree of this one when it is opened, keeping its data (as nastran.gid, SAP2000.gid).
proc GiD_Event_LoadModelSPD { filespd } {
    if { [file tail [GiD_Info project ProblemType]] ne "femgo" || $::femgo::version eq "" } {
        return
    }
    set saved [GidUtils::ReadXmlWithNameAndVersion [file rootname $filespd].xml femgo]
    if { $saved ne $::femgo::version } {
        set old [list]
        catch { set old [femgo::OldEntities] }
        set every [femgo::Value analysis results_every] ;# in Analysis before 0.23
        set revolution [expr { [femgo::Value general dimension] eq "2D" && [femgo::Value general planeType] eq "axisymmetric" }]
        GiD_Project transform_problemtype [GiD_Info project ProblemType]
        catch { femgo::MoveEntities $old }
        if { $every ne "" } {
            catch { femgo::SetValue output results_every $every }
        }
        if { $revolution } {
            catch { femgo::ToRevolution }
        }
        catch { femgo::UpgradeMaterials }
        if { [femgo::Before021 $saved] } {
            catch { femgo::Downwards }
            catch { femgo::ChooseAxes }
        }
        catch { femgo::RefreshStates }
    }
}

proc GiD_Event_SaveModelSPD { filespd } {
    if { $::femgo::version ne "" } {
        GidUtils::SaveXmlWithNameAndVersion [file rootname $filespd].xml femgo $::femgo::version
    }
}

proc GiD_Event_EndProblemtype { } {
    GiD_UnRegisterEvents PROBLEMTYPE femgo
}

namespace eval femgo {
    variable dir ""
    variable version "" ;# that of femgo.xml
}

proc femgo::SetDir { d } {
    variable dir
    variable version
    set dir $d
    if { ![catch { set f [open [file join $d femgo.xml] r]; set text [read $f]; close $f }] } {
        regexp {<Version>\s*([^<\s]+)\s*</Version>} $text -> version
    }
}

# Before021 tells whether a version is older than 0.21, or its first beta.
proc femgo::Before021 { version } {
    if { ![regexp {^\d+(\.\d+)*} $version number] } {
        return 1
    }
    return [expr { [package vcompare $number 0.21] < 0 || $version eq "0.21.0-beta1" }]
}

# ChooseAxes tells that the local axes are given in the groups of a project that gave them before there was a choice.
proc femgo::ChooseAxes { } {
    foreach group [[customlib::GetBaseRoot] selectNodes {//condition[@n='bars' or @n='shells' or @n='membranes' or @n='supports' or @n='springs']/group}] {
        foreach name {axes orientation angle axis_x} {
            set node($name) [$group selectNodes [format_xpath {./value[@n=%s]} $name]]
            set v($name) [expr { $node($name) eq "" ? "" : [string trim [$node($name) @v ""]] }]
        }
        if { $node(axes) eq "" } {
            continue
        }
        if { $node(orientation) ne "" } {
            $node(axes) setAttribute v [expr { $v(orientation) ne "" ? "direction" : "automatic" }]
        } elseif { $v(axis_x) ne "" } {
            $node(axes) setAttribute v vectors
        } elseif { [string is double -strict $v(angle)] && $v(angle) != 0 } {
            $node(axes) setAttribute v angle
        }
    }
}

# OldEntities are the groups of the elastic constraints and masses on lines and surfaces of a project made when those were
# conditions of their own (0.21.0-beta2 to 4) or springs at each node (before): each, the condition that has it now, its
# name, what it is on, its values and whether they were per node.
proc femgo::OldEntities { } {
    set old [list]
    foreach group [[customlib::GetBaseRoot] selectNodes {//condition[@n='line_springs' or @n='surface_springs' or @n='line_masses' or @n='surface_masses']/group | //condition[@n='springs' and not(value[@n='line_kux'])]/group[@ov='line' or @ov='surface']}] {
        set values [list]
        foreach value [$group selectNodes ./value] {
            lappend values [$value @n] [$value @v ""]
        }
        set condition [[$group parentNode] @n]
        set nodal [expr { $condition eq "springs" }]
        set ov [expr { $nodal ? [$group @ov] : [lindex [split $condition _] 0] }]
        lappend old [list [expr { [string match *masses $condition] ? "masses" : "springs" }] [$group @n] $ov $values $nodal]
    }
    return $old
}

# MoveEntities gives those groups to the condition that has them now. It tells which were springs at each node: their
# values are now others.
proc femgo::MoveEntities { old } {
    set root [customlib::GetBaseRoot]
    set moved [list]
    foreach item $old {
        lassign $item name group ov values nodal
        set condition [$root selectNodes [format_xpath {//condition[@n=%s]} $name]]
        foreach node [$condition selectNodes [format_xpath {./group[@n=%s and @ov=%s]} $group $ov]] {
            $node delete
        }
        set new [gid_groups_conds::addF [gid_groups_conds::nice_xpath $condition] group [list n $group ov $ov]]
        foreach value [$condition selectNodes ./value] {
            set attributes [list]
            foreach a [$value attributes] {
                if { [llength $a] == 1 } {
                    lappend attributes $a [$value getAttribute $a]
                }
            }
            set n [$value @n]
            if { [string match ${ov}_* $n] } {
                set n [string range $n [string length ${ov}_] end]
            } elseif { $n ni {axes angle axis_x axis_y} } {
                set n ""
            }
            if { $n ne "" && [dict exists $values $n] } {
                dict set attributes v [dict get $values $n]
            }
            gid_groups_conds::addF [gid_groups_conds::nice_xpath $new] value $attributes
        }
        if { $nodal } {
            lappend moved $group
        }
    }
    if { [llength $moved] && ![GidUtils::IsTkDisabled] } {
        WarnWin [= "The Elastic constraints on lines and surfaces (%s) were springs at each node. Now their stiffness is per metre of line (N/m2) or per square metre of surface (N/m3). Check their values and mesh again." [join $moved ", "]]
    }
    return $moved
}

# SetValue gives a value of a container of the tree its v.
proc femgo::SetValue { container name v } {
    set node [[customlib::GetBaseRoot] selectNodes [format_xpath {//container[@n=%s]//value[@n=%s]} $container $name]]
    [lindex $node 0] setAttribute v $v
}

# ToRevolution makes a 2D model of a project whose 2D continuum was axisymmetric (before 0.23) one of Revolution solids.
proc femgo::ToRevolution { } {
    femgo::SetValue general dimension revolution
    femgo::SetValue general planeType planeStress
    set root [customlib::GetBaseRoot]
    set condition [$root selectNodes {//condition[@n='revolution']}]
    foreach node [$root selectNodes {//condition[@n='plane']/group}] {
        set material [$node selectNodes {./value[@n='material']}]
        set new [gid_groups_conds::addF [gid_groups_conds::nice_xpath $condition] group [list n [$node @n] ov surface]]
        set attributes [list]
        set value [$condition selectNodes {./value[@n='material']}]
        foreach a [$value attributes] {
            if { [llength $a] == 1 } {
                lappend attributes $a [$value getAttribute $a]
            }
        }
        dict set attributes v [$material @v ""]
        gid_groups_conds::addF [gid_groups_conds::nice_xpath $new] value $attributes
        $node delete
    }
}

# RefreshStates gives the values of the groups of an old project the rules by which those of the conditions are shown now:
# the groups keep their own, of when they were made.
proc femgo::RefreshStates { } {
    foreach condition [[customlib::GetBaseRoot] selectNodes //condition] {
        foreach value [$condition selectNodes ./value] {
            set state [$value @state ""]
            foreach old [$condition selectNodes [format_xpath {./group/value[@n=%s]} [$value @n]]] {
                if { $state ne "" } {
                    $old setAttribute state $state
                } elseif { [$old hasAttribute state] } {
                    $old removeAttribute state
                }
            }
        }
    }
}

# AxesOf are the axes that a support or a spring may have.
proc femgo::AxesOf { } {
    return [expr { [femgo::Value general dimension] eq "3D" ? "global,angle,vectors" : "global,angle" }]
}

# PushesOf are the ways an elastic constraint may push alone.
proc femgo::PushesOf { } {
    return [expr { [femgo::Value general dimension] eq "3D" ? "no,+X,-X,+Y,-Y,+Z,-Z" : "no,+X,-X,+Y,-Y" }]
}

# Downwards gives the gravity its direction in a 2D project made before it was in Problem (the tree has that of 3D).
proc femgo::Downwards { } {
    if { [femgo::Value general dimension] ne "2D" || [femgo::Value general gravity_nx] != 0 || [femgo::Value general gravity_ny] != 0 } {
        return
    }
    foreach {name v} {gravity_ny -1 gravity_nz 0} {
        set node [[customlib::GetBaseRoot] selectNodes [format_xpath {//container[@n='general']/value[@n=%s]} $name]]
        $node setAttribute v $v
    }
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

# ReadProfiles reads the catalogue of steel profiles (profiles.csv, a copy of that of femgo), once.
proc femgo::ReadProfiles { } {
    variable dir
    variable series
    variable profiles
    variable profile_data
    if { [info exists profiles] } {
        return
    }
    set series [list]
    array set profiles {}
    array set profile_data {}
    set f [open [file join $dir profiles.csv] r]
    set lines [split [string map {\r ""} [read $f]] \n]
    close $f
    foreach line [lrange $lines 1 end] {
        set row [split $line ,]
        if { [llength $row] < 12 } {
            continue
        }
        set s [lindex $row 0]
        if { $s ni $series } {
            lappend series $s
        }
        lappend profiles($s) [lindex $row 1]
        set profile_data([lindex $row 1]) $row
    }
}

proc femgo::ProfileSeries { } {
    variable series
    femgo::ReadProfiles
    return [join $series ,]
}

# Profiles are those of the series beside the node.
proc femgo::Profiles { node } {
    variable profiles
    femgo::ReadProfiles
    set s [[$node selectNodes {../value[@n='series']}] @v ""]
    if { ![info exists profiles($s)] } {
        return ""
    }
    return [join $profiles($s) ,]
}

# ProfileChanged, when the series or the profile of a section changes: the profile is one of the series (else its first),
# and a section that had the name of a profile takes that of the new one, also in the bars that use it.
proc femgo::ProfileChanged { node } {
    variable profiles
    variable profile_data
    femgo::ReadProfiles
    set section [$node parentNode]
    set s [[$section selectNodes {./value[@n='series']}] @v ""]
    set profile [$section selectNodes {./value[@n='profile']}]
    if { [info exists profiles($s)] && [$profile @v ""] ni $profiles($s) } {
        gid_groups_conds::setAttributesN $profile [list v [lindex $profiles($s) 0]]
    }
    set new [$profile @v ""]
    set old [$section @name]
    if { $old ne $new && [femgo::LikeProfile $old] } {
        if { $new ni [split [femgo::Names section] ,] } {
            gid_groups_conds::setAttributesN $section [list name $new]
            foreach value [[customlib::GetBaseRoot] selectNodes {//condition/group/value[@n='section']}] {
                if { [$value @v ""] eq $old } {
                    gid_groups_conds::setAttributesN $value [list v $new]
                }
            }
        }
    }
    gid_groups_conds::actualize_conditions_window
}

# LikeProfile: a name is that of a profile, or of the copy of one (GiD calls HEB 301 that of HEB 300).
proc femgo::LikeProfile { name } {
    variable profiles
    if { ![regexp {^([A-Z][A-Z ]*) [0-9.x]+( cold)?([ _-]?[0-9]+)?$} $name - letters] } {
        return 0
    }
    foreach s [array names profiles] {
        if { [string match "$letters \[0-9\]*" [lindex $profiles($s) 0]] } {
            return 1
        }
    }
    return 0
}

# ProfileData are the main properties of the profile beside the node.
proc femgo::ProfileData { node } {
    variable profile_data
    femgo::ReadProfiles
    set name [[$node selectNodes {../value[@n='profile']}] @v ""]
    if { ![info exists profile_data($name)] } {
        return ""
    }
    lassign $profile_data($name) s n h b tw tf r1 r2 A Iz Iy J
    return "A=$A Iz=$Iz Iy=$Iy J=$J"
}

# ShowDisabled is Show of a value that is only to be read.
proc femgo::ShowDisabled { node rule } {
    return [expr { [femgo::Show $node $rule] eq "normal" ? "disabled" : "hidden" }]
}

# Show is the state of a node of the tree: normal when the problem, the model and the analysis chosen use it, else
# hidden (gidmodel ignores then what it holds). The rule has alternatives separated by "or", each a list of conditions
# that must all hold: key=a|b, where key is problem, dimension, planeType, type (of the analysis), geometry, method or
# damping, ov (what the group is on: point, line or surface), or .name for a value beside the node, or ./name for one inside
# it; mechanics (the problem has a structure), heat (it has temperatures)
# and plastic (a material or some bars have plasticity); custom and usual, in a material: whether its Material is
# Custom material or one of the list.
proc femgo::Show { node rule } {
    if { [catch { femgo::Holds $node $rule } holds] } {
        return normal
    }
    return [expr { $holds ? "normal" : "hidden" }]
}

proc femgo::Holds { node rule } {
    foreach alternative [split [string map {" or " \x01} $rule] \x01] {
        set all 1
        foreach condition $alternative {
            switch -- $condition {
                mechanics { set ok [expr { [femgo::Value general problem] ne "thermal" }] }
                custom { set ok [femgo::Custom $node] }
                usual { set ok [expr { ![femgo::Custom $node] }] }
                plastic { set ok [femgo::Plastic] }
                heat { set ok [expr { [femgo::Value general problem] in {thermal thermomechanical} }] }
                default {
                    lassign [split $condition =] key wanted
                    if { [string range $key 0 1] eq "./" } {
                        set v [[$node selectNodes [format_xpath {./value[@n=%s]} [string range $key 2 end]]] @v ""]
                    } elseif { [string index $key 0] eq "." } {
                        set v [[$node selectNodes [format_xpath {../value[@n=%s]} [string range $key 1 end]]] @v ""]
                    } elseif { $key eq "ov" } {
                        set v [[$node selectNodes {ancestor-or-self::*[@ov][1]}] @ov]
                    } elseif { $key in {problem dimension planeType} } {
                        set v [femgo::Value general $key]
                    } else {
                        set v [femgo::Value analysis $key]
                    }
                    set ok [expr { $v in [split $wanted |] }]
                }
            }
            if { !$ok } {
                set all 0
                break
            }
        }
        if { $all } {
            return 1
        }
    }
    return 0
}

# Custom tells whether the material of a value beside the node is a custom one (its values in the tree).
proc femgo::Custom { node } {
    set usual [[$node selectNodes {../value[@n='usual']}] @v ""]
    return [expr { $usual in [list "" "Custom material"] }]
}

# UsualMaterials is the list of Material: Custom material and those of femgo (materials.txt, from fem/materials.csv).
proc femgo::UsualMaterials { } {
    variable dir
    variable usual_materials
    if { ![info exists usual_materials] } {
        set usual_materials [list "Custom material"]
        set f [open [file join $dir materials.txt] r]
        fconfigure $f -encoding utf-8
        foreach line [split [string map {\r ""} [read $f]] \n] {
            if { $line ne "" } {
                lappend usual_materials $line
            }
        }
        close $f
    }
    return [join $usual_materials ,]
}

# UpgradeMaterials gives the materials of a tree from before Type theirs: Custom material where no usual one was given,
# and orthotropic where E2 was (fabric for one named Fabric).
proc femgo::UpgradeMaterials { } {
    set root [customlib::GetBaseRoot]
    foreach block [$root selectNodes {//blockdata[@n='material']}] {
        set usual [$block selectNodes {./value[@n='usual']}]
        if { $usual ne "" && [$usual @v ""] eq "" } {
            $usual setAttribute v "Custom material"
        }
        set kind [$block selectNodes {./value[@n='kind']}]
        set e2 [$block selectNodes {./value[@n='E2']}]
        if { $kind ne "" && $e2 ne "" && [$e2 @v ""] ne "" } {
            $kind setAttribute v [expr { [string match -nocase *fabric* [$block @name]] ? "fabric" : "orthotropic" }]
        }
    }
}

proc femgo::Plastic { } {
    set xpath {//blockdata[@n='material']/value[@n='plasticity' and @v='1'] | //condition[@n='bars']/group/value[@n='plasticHinges' and @v='1']}
    return [expr { [llength [[customlib::GetBaseRoot] selectNodes $xpath]] > 0 }]
}

# Analyses are those of the problem chosen.
proc femgo::Analyses { } {
    switch -- [femgo::Value general problem] {
        thermal { return static,thermalTransient }
        thermomechanical { return thermomechanical }
    }
    return static,modal,buckling,transient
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

# GiD does not mesh the lines on the sides of a surface unless it is told to: those of Bars (the cables on the edges of a
# fabric, the beams under a slab) are, and those with a mass or springs; nor the faces of a volume: those
# with a mass or springs are.
proc femgo::BeforeMeshGeneration { element_size } {
    # a group made for a condition on nodes (the springs of old projects) does not take elements until it is told to
    foreach node [[customlib::GetBaseRoot] selectNodes {//condition[@n='springs' or @n='masses']/group[@ov='line' or @ov='surface']}] {
        set group [$node @n]
        if { [GiD_Groups exists $group] } {
            set types [GiD_Groups get allowed_types $group]
            if { "elements" ni $types } {
                GiD_Process 'Groups Edit Allowed_types $group {*}$types elements escape
            }
        }
    }
    foreach node [[customlib::GetBaseRoot] selectNodes {//condition[@n='springs' or @n='masses']/group[@ov='surface']}] {
        set group [$node @n]
        if { [GiD_Groups exists $group] && [llength [set surfaces [GiD_EntitiesGroups get $group surfaces]]] } {
            GiD_Process Mescape Meshing MeshCriteria Mesh Surfaces {*}$surfaces escape
        }
    }
    foreach node [[customlib::GetBaseRoot] selectNodes {//condition[@n='bars']/group | //condition[@n='springs' or @n='masses']/group[@ov='line']}] {
        set group [$node @n]
        if { ![GiD_Groups exists $group] } {
            continue
        }
        set lines [GiD_EntitiesGroups get $group lines]
        if { [llength $lines] } {
            GiD_Process Mescape Meshing MeshCriteria Mesh Lines {*}$lines escape
        }
    }
}

# Groups are the groups that conditions of the tree use, and then the others of the model: OSI4IOT gives them data.
proc femgo::Groups { } {
    set root [customlib::GetBaseRoot]
    set groups [list]
    foreach node [$root selectNodes {//condition/group}] {
        set name [$node @n]
        if { [lsearch -exact $groups $name] < 0 } {
            lappend groups $name
        }
    }
    foreach name [GiD_Groups list] {
        if { [lsearch -exact $groups $name] < 0 } {
            lappend groups $name
        }
    }
    return $groups
}

proc femgo::WriteCalculationFile { filename } {
    if { [GiD_Info Mesh NumElements] == 0 } {
        error [= "there is no mesh: generate it (Mesh > Generate mesh)"]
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

# Runs tells whether a femgo exists and runs here (one with MUMPS asks for a system as recent as that it was built for).
proc femgo::Runs { program } {
    if { ![file isfile $program] } {
        return 0
    }
    if { ![file executable $program] } {
        catch { file attributes $program -permissions u+x }
    }
    return [expr { ![catch { exec $program version 2>@1 }] }]
}

# Program is the femgo that calculates: that of the tree; the one installed with the problemtype, in its folder exec
# (femgo-<system>-<machine>-solvers, with MUMPS and the iterative solver, if it runs in this machine; else
# femgo-<system>-<machine>: as the zips of the releases bring them); or the one in the PATH or in the bin folder of Go.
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
        set solvers [file join $dir exec "femgo-windows-amd64-solvers.exe"]
        if { [femgo::Runs $solvers] } {
            return [file nativename $solvers]
        }
    } else {
        set candidate [file join $dir exec "femgo-[string tolower $::tcl_platform(os)]-$machine"]
        # an unzip that lost the permissions
        if { [file isfile $candidate] && ![file executable $candidate] } {
            catch { file attributes $candidate -permissions u+x }
        }
        if { [femgo::Runs "$candidate-solvers"] } {
            return [file nativename "$candidate-solvers"]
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
    error [= "femgo was not found. Install the problemtype from the zip of your system in the releases of github.com/osi4iot/fem_go_lib, install femgo with Go (go install github.com/osi4iot/fem_go_lib/cmd/femgo@latest) or give its path in Calculation > femgo program"]
}
