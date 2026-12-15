# The results of femgo in the postprocess of GiD: a tree with what the calculation gave, by kind of element, each shown
# the way it is usually seen (diagrams along the bars, contours on shells and solids, vectors for the reactions and the
# principal directions). Picking an item draws it; the analysis and the step are chosen above, and "Deformed shape"
# draws it on the deformed geometry or the original one.
#
# The tree (Window) needs Tk; what it shows (Items) and draws (Show) do not, so that they run in GiD without windows too.

namespace eval femgo::post {
    variable analysis ""
    variable step ""
    variable shown ""   ;# the item drawn last, drawn again in another analysis or step
    variable w .gid.central.femgo_post ;# a pane on the left of the drawing, as the tree of the preprocess
    variable width 300
    variable playing ""   ;# the "after" of the animation, "" when stopped
    variable frame 0
    variable deformed 0 ;# on the deformed geometry (off each time the postprocess opens)
}

# Catalog: the results of femgo and how each is shown. Each line: the group in the tree, the label, the result of GiD,
# its component (empty: the only one) and the view: contour, diagram (along the bars) or vectors. The labels use \u escapes so that the file is plain ASCII.
proc femgo::post::Catalog { } {
    set s \u03c3 ;# sigma
    set t \u03c4 ;# tau
    set e \u03b5 ;# epsilon
    set g \u03b3 ;# gamma
    return [list \
        [list Displacements "Total |u|" Displacements |Displacements| contour] \
        [list Displacements ux Displacements X-Displ contour] \
        [list Displacements uy Displacements Y-Displ contour] \
        [list Displacements uz Displacements Z-Displ contour] \
        [list "Mode" "Total |u|" Mode |Mode| contour] \
        [list "Mode" ux Mode X-Mode contour] \
        [list "Mode" uy Mode Y-Mode contour] \
        [list "Mode" uz Mode Z-Mode contour] \
        [list Rotations rx Rotations X-Rotation contour] \
        [list Rotations ry Rotations Y-Rotation contour] \
        [list Rotations rz Rotations Z-Rotation contour] \
        [list Reactions Forces Reactions |Reactions| vectors] \
        [list Reactions Moments M_Reactions |M_Reactions| vectors] \
        [list Reactions "Fx" Reactions_by_axis//Fx |Fx| vectors] \
        [list Reactions "Fy" Reactions_by_axis//Fy |Fy| vectors] \
        [list Reactions "Fz" Reactions_by_axis//Fz |Fz| vectors] \
        [list Velocities vx Vx "" contour] \
        [list Velocities vy Vy "" contour] \
        [list Velocities vz Vz "" contour] \
        [list Accelerations ax Ax "" contour] \
        [list Accelerations ay Ay "" contour] \
        [list Accelerations az Az "" contour] \
        [list Contact Pressure Contact_Pressure "" contour] \
        [list Contact "Wear depth" Wear "" contour] \
        [list "" Temperature Temperature "" contour] \
        [list "" Potential Potential "" contour] \
        [list Bars "Axial force N" Beams//Axial_Force "" diagram] \
        [list Bars "Shear force Vy" Beams//Y'_Shear "" diagram] \
        [list Bars "Shear force Vz" Beams//Z'_Shear "" diagram] \
        [list Bars "Torsion T" Beams//Torsion "" diagram] \
        [list Bars "Bending moment My" Beams//Y'_Moments "" diagram] \
        [list Bars "Bending moment Mz" Beams//Z'_Moments "" diagram] \
        [list "Shells//Membrane forces" Nx Shells//Axial_Force Sxx contour] \
        [list "Shells//Membrane forces" Ny Shells//Axial_Force Syy contour] \
        [list "Shells//Membrane forces" Nxy Shells//Axial_Force Sxy contour] \
        [list "Shells//Membrane forces" N1 Shells//Axial_Force Si-Axial_Force contour] \
        [list "Shells//Membrane forces" N2 Shells//Axial_Force Sii-Axial_Force contour] \
        [list "Shells//Membrane forces" "Principal directions" Shells//Axial_Force All vectors] \
        [list "Shells//Moments" Mx Shells//Moments Sxx contour] \
        [list "Shells//Moments" My Shells//Moments Syy contour] \
        [list "Shells//Moments" Mxy Shells//Moments Sxy contour] \
        [list "Shells//Moments" M1 Shells//Moments Si-Moments contour] \
        [list "Shells//Moments" M2 Shells//Moments Sii-Moments contour] \
        [list "Shells//Moments" "Principal directions" Shells//Moments All vectors] \
        [list "Shells//Shear forces" Qx Shells//Shear Qx' contour] \
        [list "Shells//Shear forces" Qy Shells//Shear Qy' contour] \
        [list "Shells//Shear forces" |Q| Shells//Shear |Shear| contour] \
        [list "Shells//Stresses, top face" ${s}x Shells//Stresses_Top Sxx contour] \
        [list "Shells//Stresses, top face" ${s}y Shells//Stresses_Top Syy contour] \
        [list "Shells//Stresses, top face" ${t}xy Shells//Stresses_Top Sxy contour] \
        [list "Shells//Stresses, top face" ${s}1 Shells//Stresses_Top Si-Stresses_Top contour] \
        [list "Shells//Stresses, top face" ${s}2 Shells//Stresses_Top Sii-Stresses_Top contour] \
        [list "Shells//Stresses, bottom face" ${s}x Shells//Stresses_Bottom Sxx contour] \
        [list "Shells//Stresses, bottom face" ${s}y Shells//Stresses_Bottom Syy contour] \
        [list "Shells//Stresses, bottom face" ${t}xy Shells//Stresses_Bottom Sxy contour] \
        [list "Shells//Stresses, bottom face" ${s}1 Shells//Stresses_Bottom Si-Stresses_Bottom contour] \
        [list "Shells//Stresses, bottom face" ${s}2 Shells//Stresses_Bottom Sii-Stresses_Bottom contour] \
        [list "Solids//Stresses" "Von Mises" Solids//Von_Mises "" contour] \
        [list "Solids//Stresses" ${s}x Solids//Stresses Sxx contour] \
        [list "Solids//Stresses" ${s}y Solids//Stresses Syy contour] \
        [list "Solids//Stresses" ${s}z Solids//Stresses Szz contour] \
        [list "Solids//Stresses" ${t}xy Solids//Stresses Sxy contour] \
        [list "Solids//Stresses" ${t}yz Solids//Stresses Syz contour] \
        [list "Solids//Stresses" ${t}xz Solids//Stresses Sxz contour] \
        [list "Solids//Stresses" ${s}1 Solids//Stresses Si-Stresses contour] \
        [list "Solids//Stresses" ${s}2 Solids//Stresses Sii-Stresses contour] \
        [list "Solids//Stresses" ${s}3 Solids//Stresses Siii-Stresses contour] \
        [list "Solids//Stresses" "Principal directions" Solids//Stresses All vectors] \
        [list "Solids//Strains" ${e}xx Solids//Strains Eps_xx contour] \
        [list "Solids//Strains" ${e}yy Solids//Strains Eps_yy contour] \
        [list "Solids//Strains" ${e}zz Solids//Strains Eps_zz contour] \
        [list "Solids//Strains" "${e}xy = ${g}xy/2" Solids//Strains Eps_xy contour] \
        [list "Solids//Strains" "${e}yz = ${g}yz/2" Solids//Strains Eps_yz contour] \
        [list "Solids//Strains" "${e}xz = ${g}xz/2" Solids//Strains Eps_xz contour] \
        [list "Solids//Strains" ${e}1 Solids//Strains Si-Strains contour] \
        [list "Solids//Strains" ${e}2 Solids//Strains Sii-Strains contour] \
        [list "Solids//Strains" ${e}3 Solids//Strains Siii-Strains contour] \
        [list "2D continuum//Stresses" "Von Mises" Von_Mises "" contour] \
        [list "2D continuum//Stresses" ${s}x Stresses Sxx contour] \
        [list "2D continuum//Stresses" ${s}y Stresses Syy contour] \
        [list "2D continuum//Stresses" ${t}xy Stresses Sxy contour] \
        [list "2D continuum//Stresses" ${s}z Stresses Szz contour] \
        [list "2D continuum//Stresses" ${s}1 Stress_1 "" contour] \
        [list "2D continuum//Stresses" ${s}2 Stress_2 "" contour] \
        [list "2D continuum//Stresses" "Principal directions" Stresses All vectors] \
        [list "2D continuum//Strains" ${e}xx Strains Eps_xx contour] \
        [list "2D continuum//Strains" ${e}yy Strains Eps_yy contour] \
        [list "2D continuum//Strains" "${e}xy = ${g}xy/2" Strains Eps_xy contour] \
        [list "2D continuum//Strains" ${e}zz Strains Eps_zz contour] \
        [list "2D continuum//Strains" ${e}1 Eps_1 "" contour] \
        [list "2D continuum//Strains" ${e}2 Eps_2 "" contour] \
    ]
}

# Analyses are the analyses of the results loaded, and Steps the steps of one.
proc femgo::post::Analyses { } {
    return [GiD_Info postprocess get all_analysis]
}

proc femgo::post::Steps { analysis } {
    return [GiD_Info postprocess get all_steps $analysis]
}

# Select chooses the analysis and the step (by default the first, and the first step) whose results the tree shows.
proc femgo::post::Select { {wanted ""} {wantedStep ""} } {
    variable analysis
    variable step
    set all [Analyses]
    if { $wanted eq "" || [lsearch -exact $all $wanted] < 0 } {
        set wanted [lindex $all 0]
    }
    set steps [Steps $wanted]
    if { $wantedStep eq "" || [lsearch -exact $steps $wantedStep] < 0 } {
        set wantedStep [lindex $steps 0]
        if { $wanted eq "Static" } { ;# the load steps of a nonlinear one: the last, with all the loads
            set wantedStep [lindex $steps end]
        }
    }
    set analysis $wanted
    set step $wantedStep
}

# Components are the components of a result in the analysis and step chosen, or "" when it is not there.
proc femgo::post::Components { result } {
    variable analysis
    variable step
    if { [lsearch -exact [GiD_Info postprocess get results_list contour_fill $analysis $step] $result] < 0 } {
        return ""
    }
    return [GiD_Info postprocess get components_list contour_fill $result $analysis $step]
}

# Items are the entries of the tree for the analysis chosen: {group label result component view}, those of the catalog
# whose result and component are there, then the other results of the calculation (a plastic strain...) as contours in
# the group Other. A component that is only noise beside the others of its kind (uz of a plane model, My of bars that
# bend only about z) is left out. They are the same for all the steps of an analysis, looked at in its last one (that of
# a transient or a path, where the first may be all zeros), and kept until other results are read.
proc femgo::post::Items { } {
    variable analysis
    variable items
    if { ![info exists items($analysis)] } {
        set items($analysis) [Find $analysis [lindex [Steps $analysis] end]]
    }
    return $items($analysis)
}

proc femgo::post::Forget { } {
    variable items
    array unset items
}

# The results along the bars whose sizes are compared, forces with forces and moments with moments.
proc femgo::post::Kin { result } {
    switch -- $result {
        Beams//Axial_Force - Beams//Y'_Shear - Beams//Z'_Shear { return bar-forces }
        Beams//Torsion - Beams//Y'_Moments - Beams//Z'_Moments { return bar-moments }
        Shells//Axial_Force - Shells//Shear { return shell-forces }
        Vx - Vy - Vz { return velocities }
        Ax - Ay - Az { return accelerations }
    }
    return $result
}

proc femgo::post::Find { analysis step } {
    set items [list]
    set known [dict create]
    set have [dict create]
    foreach result [GiD_Info postprocess get results_list contour_fill $analysis $step] {
        dict set have $result [GiD_Info postprocess get components_list contour_fill $result $analysis $step]
    }
    set peaks [dict create]
    set largest [dict create]
    foreach entry [Catalog] {
        lassign $entry group label result component view
        if { ![dict exists $have $result] } {
            continue
        }
        dict set known $result 1
        set components [dict get $have $result]
        if { $component eq "" } {
            set component [lindex $components 0]
        } elseif { $component ne "All" && [lsearch -exact $components $component] < 0 } {
            continue
        }
        set peak [Peak $result $component $analysis $step]
        set kin [Kin $result]
        if { ![dict exists $largest $kin] || $peak > [dict get $largest $kin] } {
            dict set largest $kin $peak
        }
        lappend items [list $group $label $result $component $view]
        lappend peaks $peak
    }
    set kept [list]
    foreach item $items peak $peaks {
        set most [dict get $largest [Kin [lindex $item 2]]]
        if { $most == 0 || $peak > 1e-8 * $most } {
            lappend kept $item
        }
    }
    foreach result [dict keys $have] {
        if { ![dict exists $known $result] && ![string match *Rotations $result] } {
            set components [dict get $have $result]
            set component [lindex $components end] ;# the modulus of a vector, or the only one
            lappend kept [list Other [string map {// " " _ " "} $result] $result $component contour]
        }
    }
    return $kept
}

# Peak is the largest absolute value of a component of a result; of one that GiD calculates (a modulus, a principal
# value), the largest of all the components of the result.
proc femgo::post::Peak { result component analysis step } {
    if { [catch { GiD_Result get -array [list $result $analysis $step] } got] } {
        return 0
    }
    set names [lrange [lindex $got 2] 1 end]
    set columns [lindex [lindex $got 3] 1]
    set at [lsearch -exact $names $component]
    if { $at >= 0 && $at < [llength $columns] } {
        set columns [list [lindex $columns $at]]
    } elseif { [regexp {^[XYZ]-} $component] } {
        return 0.0 ;# a component that was not written: z of a plane model
    }
    set peak 0.0
    foreach column $columns {
        foreach v $column {
            if { [string is double -strict $v] && abs($v) > $peak && abs($v) < 1e38 } { ;# -3.4e38: no value there
                set peak [expr { abs($v) }]
            }
        }
    }
    return $peak
}

# Show draws an item of the tree in the analysis and step chosen, on the deformed geometry when Deformed shape is on.
# The scale of the deformation, a diagram or vectors is that of the last step of the analysis, the same for all its
# steps (the largest values are usually there).
proc femgo::post::Show { result component view } {
    variable analysis
    variable step
    variable shown
    set shown [list $result $component $view]
    set last [lindex [Steps $analysis] end]
    set select [list Mescape Results AnalysisSel $analysis $step]
    variable deformed
    if { $deformed } {
        set shape [Shape]
        set factor [GiD_Info postprocess get main_geom_factor $analysis $last $shape]
        GiD_Process {*}$select Geometry Deformation $shape $factor escape
    } else {
        GiD_Process {*}$select Geometry Original escape
    }
    switch -- $view {
        contour {
            GiD_Process {*}$select ContourFill $result $component
        }
        diagram {
            if { ![info exists ::femgo::post::elevations] } { ;# coloured as a contour, while the tree is open
                variable elevations [GiD_Set PostLineDiagrams(ShowElevations)]
                GiD_Set PostLineDiagrams(ShowElevations) ContFillLine
            }
            set factor [GiD_Info postprocess get cur_diagram_factor $result $component $analysis $last]
            GiD_Process {*}$select LineDiagram ScalarDiagram $result $component $factor
        }
        vectors {
            if { [string match Reactions_by_axis//* $result] } {
                # GiD gives these 1e-20: the scale of the whole reactions, so that the longest arrow of the component is
                # as long as the longest of them (the bending of a cantilever has its x far larger than its y)
                set factor [GiD_Info postprocess get cur_vector_factor Display_Vectors Reactions $analysis $last]
                set mine [Peak $result $component $analysis $last]
                if { $mine > 0 } {
                    set factor [expr { $factor * [Peak Reactions |Reactions| $analysis $last] / $mine }]
                }
            } else {
                set factor [GiD_Info postprocess get cur_vector_factor Display_Vectors $result $analysis $last]
            }
            GiD_Process {*}$select DisplayVectors $result $component $factor
        }
    }
    GiD_Process escape escape escape
    GiD_Redraw
}

# Shape is the result that deforms the geometry: the mode of a mode or buckling shape, else the displacements.
proc femgo::post::Shape { } {
    return [expr { [Components Mode] ne "" ? "Mode" : "Displacements" }]
}

# Again draws the item drawn last in the analysis and step chosen now, if it is there; else the first item.
proc femgo::post::Again { } {
    variable shown
    set items [Items]
    foreach item $items {
        lassign $item group label result component view
        if { [list $result $component $view] eq $shown } {
            Show $result $component $view
            return
        }
    }
    if { [llength $items] } {
        lassign [lindex $items 0] group label result component view
        Show $result $component $view
    }
}

# What tells the analysis and step chosen: the frequency of a mode, the factor of a buckling shape, the time of a transient.
proc femgo::post::StepText { } {
    variable analysis
    variable step
    if { [string match Mode_* $analysis] } {
        return [format "f = %.6g Hz" $step]
    } elseif { [string match Buckling_* $analysis] } {
        return [format "load factor = %.6g" $step]
    } elseif { [llength [Steps $analysis]] > 1 && $analysis eq "Static" } { ;# the load steps of a nonlinear one
        return [format "load factor = %.6g" $step]
    } elseif { [llength [Steps $analysis]] > 1 } {
        return [format "t = %.6g" $step]
    }
    return ""
}

# Animated is "shape" for a mode or a buckling shape (the shape swings), "steps" for an analysis of several steps (a
# transient, a path: its steps one after the other), and "" for the rest.
proc femgo::post::Animated { } {
    variable analysis
    if { [string match Mode_* $analysis] || [string match Buckling_* $analysis] } {
        return shape
    } elseif { [llength [Steps $analysis]] > 1 } {
        return steps
    }
    return ""
}

# Animate starts or stops the animation of the analysis chosen, with what is drawn.
proc femgo::post::Animate { } {
    variable playing
    if { $playing ne "" } {
        Stop
        return
    }
    set kind [Animated]
    if { $kind eq "" } {
        return
    }
    variable frame 0
    if { $kind eq "shape" } {
        variable analysis
        variable step
        variable shown
        set result [Shape]
        variable base [GiD_Info postprocess get main_geom_factor $analysis $step $result]
        variable shapeOf $result
        if { $shown eq "" } {
            Show $result |$result| contour
        }
    }
    Frame $kind
}

proc femgo::post::Stop { } {
    variable playing
    if { $playing ne "" } {
        after cancel $playing
        set playing ""
        if { [Animated] eq "shape" } {
            Again ;# the shape still
        }
    }
    UpdateButtons
}

# Frame draws the next frame of the animation and asks for the one after it.
proc femgo::post::Frame { kind } {
    variable playing
    after cancel $playing
    variable frame
    variable analysis
    variable step
    if { $kind eq "shape" } {
        variable base
        variable shapeOf
        set f [expr { $base * sin(2.0 * acos(-1) * $frame / 24.0) }]
        GiD_Process Mescape Results AnalysisSel $analysis $step Geometry Deformation $shapeOf $f escape escape escape
        GiD_Redraw
        set wait 50
    } else {
        set steps [Steps $analysis]
        set step [lindex $steps [expr { $frame % [llength $steps] }]]
        Again
        set wait 120
    }
    incr frame
    set playing [after $wait [list femgo::post::Frame $kind]]
    UpdateButtons
}

# Graphable: the item drawn last can be followed in time, when the analysis has several steps and the result is on the
# nodes (those of the bars and the shells are on their elements).
proc femgo::post::Graphable { } {
    variable shown
    lassign $shown result component view
    return [expr { [Animated] eq "steps" && $shown ne "" && $component ne "All"
        && ![string match Beams//* $result] && ![string match Shells//* $result] }]
}

# Graph asks GiD for the evolution in time of the item drawn last at the nodes that are picked (Escape to end); GiD
# shows it in its window of graphs.
proc femgo::post::Graph { } {
    variable shown
    if { ![Graphable] } {
        return
    }
    Stop
    lassign $shown result component view
    GidUtils::SetWarnLine [= "Pick the nodes whose %s to follow in time, then Escape" $component]
    GiD_Process Mescape Results Graphs PointEvolution $result $component
}

# --- the window, with Tk ---

proc femgo::post::Open { } {
    if { [info commands winfo] eq "" || [GidUtils::IsTkDisabled] } {
        return
    }
    if { [catch { Select } ] || [Analyses] eq "" } {
        return
    }
    variable deformed 0
    Window
}

# Loaded: other results were read (the calculation again, or File > Open) while in the postprocess.
proc femgo::post::Loaded { filename } {
    variable shown ""
    Stop
    Forget
    Open
}

proc femgo::post::Close { } {
    variable w
    Stop
    Undock
    if { [info exists ::femgo::post::elevations] } { ;# the diagrams as the user had them
        catch { GiD_Set PostLineDiagrams(ShowElevations) $::femgo::post::elevations }
        unset ::femgo::post::elevations
    }
}

# Drawing is the widget where GiD draws, and Panes the panedwindow that has it beside the panes on its sides (made
# here when there is none, as the tree of CustomLib does in the preprocess).
proc femgo::post::Drawing { } {
    if { [info procs GidUtils::GetMainDrawAreaWidget] ne "" } {
        return [GidUtils::GetMainDrawAreaWidget]
    } elseif { [winfo exists .gid.central.wins] } {
        return .gid.central.wins
    }
    return .gid.central.s
}

proc femgo::post::Panes { } {
    if { ![info exists ::GidPriv(pwCentral)] } {
        set ::GidPriv(pwCentral) .gid.central.pwCentral
    }
    set pw $::GidPriv(pwCentral)
    if { ![winfo exists $pw] } {
        set drawing [Drawing]
        set manager [winfo manager $drawing]
        set how [$manager info $drawing]
        $manager forget $drawing
        panedwindow $pw -bd 0 -showhandle 0 -sashpad 1 -sashrelief sunken -opaqueresize 0
        $manager $pw {*}$how
        $pw add $drawing -stretch always -minsize 60
        raise $drawing
        if { $drawing eq ".gid.central.wins" } {
            raise .gid.central.s
        }
    }
    return $pw
}

# Undock takes the pane away, keeping its width, and the panedwindow too when only the drawing is left in it.
proc femgo::post::Undock { } {
    variable w
    variable width
    if { [info commands winfo] eq "" || ![winfo exists $w] } {
        return
    }
    set width [winfo width $w]
    if { [info exists ::GidPriv(pwCentral)] && [winfo exists $::GidPriv(pwCentral)] } {
        set pw $::GidPriv(pwCentral)
        set panes [$pw panes]
        if { [lsearch $panes $w] >= 0 } {
            if { [llength $panes] == 2 } {
                set drawing [lindex [lsearch -inline -all -not -exact $panes $w] 0]
                set manager [winfo manager $pw]
                set how [$manager info $pw]
                $pw forget $w
                $manager $drawing {*}$how
                update idletasks
                destroy $pw
                unset ::GidPriv(pwCentral)
            } else {
                $pw forget $w
            }
        }
    }
    destroy $w
}

proc femgo::post::Window { } {
    variable w
    variable width
    if { ![winfo exists $w] } {
        ttk::frame $w
        ttk::frame $w.head
        ttk::label $w.head.title -text [= "femgo results"] -font BoldFont
        ttk::button $w.head.close -text x -width 2 -command femgo::post::Close
        pack $w.head.title -side left -padx 4
        pack $w.head.close -side right
        ttk::frame $w.top
        ttk::label $w.top.la -text [= "Analysis"]
        ttk::combobox $w.top.analysis -state readonly -textvariable ::femgo::post::analysis -width 12
        ttk::label $w.top.ls -text [= "Step"]
        ttk::combobox $w.top.step -state readonly -textvariable ::femgo::post::step -width 12
        grid $w.top.la $w.top.analysis -sticky w -padx 2 -pady 2
        grid $w.top.ls $w.top.step -sticky w -padx 2 -pady 2
        ttk::label $w.top.value
        grid x $w.top.value -sticky w -padx 2
        ttk::checkbutton $w.top.deformed -text [= "Deformed shape"] -variable ::femgo::post::deformed \
            -command { if { $::femgo::post::playing eq "" } { femgo::post::Again } }
        grid $w.top.deformed - -sticky w -padx 2 -pady {2 4}
        grid configure $w.top.analysis $w.top.step -sticky ew
        grid columnconfigure $w.top 1 -weight 1
        bind $w.top.analysis <<ComboboxSelected>> { femgo::post::Stop; femgo::post::Select $::femgo::post::analysis; femgo::post::Fill; femgo::post::Again }
        bind $w.top.step <<ComboboxSelected>> { femgo::post::Stop; femgo::post::Fill; femgo::post::Again }

        ttk::treeview $w.tree -show tree -selectmode browse -yscrollcommand [list $w.scroll set]
        ttk::scrollbar $w.scroll -orient vertical -command [list $w.tree yview]
        bind $w.tree <<TreeviewSelect>> femgo::post::Picked

        ttk::frame $w.buttons
        ttk::button $w.buttons.animate -text [= "Animate"] -command femgo::post::Animate
        ttk::button $w.buttons.graph -text [= "Graph"] -command femgo::post::Graph
        ttk::button $w.buttons.summary -text [= "Summary"] -command femgo::post::Summary
        grid $w.buttons.animate $w.buttons.graph $w.buttons.summary -sticky ew -padx 1 -pady 4
        grid columnconfigure $w.buttons {0 1 2} -weight 1 -uniform b
        bind $w <Destroy> {+if { "%W" eq $::femgo::post::w } { femgo::post::Stop } }

        grid $w.head - -sticky ew -pady {2 0}
        grid $w.top - -sticky ew
        grid $w.tree $w.scroll -sticky nsew
        grid $w.buttons - -sticky ew
        grid rowconfigure $w 2 -weight 1
        grid columnconfigure $w 0 -weight 1

        set pw [Panes]
        $pw add $w -before [Drawing] -width $width -stretch never -minsize 60
        raise $w
        update idletasks
        GiD_Process 'Zoom Frame escape ;# the model in the drawing, narrower now
    }
    Fill
    Again
}

# Fill writes the tree of the analysis and step chosen.
proc femgo::post::Fill { } {
    variable w
    variable analysis
    if { ![winfo exists $w] } {
        return
    }
    $w.top.analysis configure -values [Analyses]
    $w.top.step configure -values [Steps $analysis]
    UpdateButtons
    $w.tree delete [$w.tree children {}]
    set groups [dict create]
    foreach item [Items] {
        lassign $item group label result component view
        set parent {}
        set path ""
        foreach part [split [string map {// \x01} $group] \x01] {
            if { $part eq "" } {
                continue
            }
            append path /$part
            if { ![dict exists $groups $path] } {
                dict set groups $path [$w.tree insert $parent end -text $part -open 1]
            }
            set parent [dict get $groups $path]
        }
        $w.tree insert $parent end -text $label -values [list $result $component $view]
    }
}

# UpdateButtons writes the value of the step and lets the animation be started when there is something to animate.
proc femgo::post::UpdateButtons { } {
    variable w
    variable playing
    if { [info commands winfo] eq "" || ![winfo exists $w] } {
        return
    }
    $w.top.value configure -text [StepText]
    $w.buttons.animate configure -text [expr { $playing ne "" ? [= "Stop"] : [= "Animate"] }] \
        -state [expr { [Animated] ne "" ? "normal" : "disabled" }]
    $w.buttons.graph configure -state [expr { [Graphable] ? "normal" : "disabled" }]
}

proc femgo::post::Picked { } {
    variable w
    set id [lindex [$w.tree selection] 0]
    set values [$w.tree item $id -values]
    if { [llength $values] == 3 } {
        Show {*}$values
        UpdateButtons
    }
}

# Summary shows the summary that femgo wrote at the end of the calculation, in <project>.log.
proc femgo::post::Summary { } {
    set model [GiD_Info Project ModelName]
    if { [file extension $model] eq ".gid" } {
        set model [file rootname $model]
    }
    set log [file join $model.gid [file tail $model].log]
    if { [catch { set f [open $log r]; fconfigure $f -encoding utf-8; set text [read $f]; close $f }] } {
        WarnWin [= "There is no log of the calculation: %s" $log]
        return
    }
    set at [string first "\nSummary\n" $text]
    if { $at >= 0 } {
        set text [string range $text $at+1 end]
    }
    set s .gid.femgo_summary
    destroy $s
    toplevel $s
    wm title $s [= "femgo summary"]
    text $s.text -wrap none -font TkFixedFont -width 90 -height 24 -yscrollcommand [list $s.y set]
    ttk::scrollbar $s.y -orient vertical -command [list $s.text yview]
    $s.text insert end $text
    $s.text configure -state disabled
    grid $s.text $s.y -sticky nsew
    grid rowconfigure $s 0 -weight 1
    grid columnconfigure $s 0 -weight 1
}
