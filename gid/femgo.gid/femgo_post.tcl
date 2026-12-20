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
    variable scale 1.0  ;# the deformation, times the scale GiD chooses (the slider); it opens at the true size (Start)
    variable factor ""  ;# the factor of the deformation drawn: that scale times GiD's, or what was typed
    variable loop 0     ;# the animation starts again at its end
    variable position 0 ;# where the animation is: the step, or the frame of the swing of a shape (the slider)
    variable redraw ""  ;# the "after" of a redraw asked by a slider
    variable autos {}   ;# the factor of the deformation that GiD chooses, by analysis
}

# Frames of the swing of a mode or buckling shape.
proc femgo::post::Swing { } {
    return 24
}

# Catalog: the results of femgo and how each is shown. Each line: the group in the tree, the label, the result of GiD,
# its component (empty: the only one; several: the first that is there, the others being the names before 0.21) and the view: contour, diagram (along the bars), vectors or axes (the local ones). The labels use \u escapes so that the file is plain ASCII.
proc femgo::post::Catalog { } {
    set s \u03c3 ;# sigma
    set t \u03c4 ;# tau
    set e \u03b5 ;# epsilon
    set g \u03b3 ;# gamma
    set list [list \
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
        [list "Reactions//Force reactions" Fx Reactions_by_axis//Fx |Fx| vectors] \
        [list "Reactions//Force reactions" Fy Reactions_by_axis//Fy |Fy| vectors] \
        [list "Reactions//Force reactions" Fz Reactions_by_axis//Fz |Fz| vectors] \
        [list "Reactions//Force reactions" All Reactions |Reactions| vectors] \
        [list "Reactions//Moment reactions" Mrx M_Reactions_by_axis//Mrx |Mrx| vectors] \
        [list "Reactions//Moment reactions" Mry M_Reactions_by_axis//Mry |Mry| vectors] \
        [list "Reactions//Moment reactions" Mrz M_Reactions_by_axis//Mrz |Mrz| vectors] \
        [list "Reactions//Moment reactions" All M_Reactions |M_Reactions| vectors] \
        [list "Reactions//Elastic surfaces" px Elastic_surfaces//px "" contour] \
        [list "Reactions//Elastic surfaces" py Elastic_surfaces//py "" contour] \
        [list "Reactions//Elastic surfaces" pz Elastic_surfaces//pz "" contour] \
        [list "Reactions//Elastic surfaces" mx Elastic_surfaces//mx "" contour] \
        [list "Reactions//Elastic surfaces" my Elastic_surfaces//my "" contour] \
        [list "Reactions//Elastic surfaces" mz Elastic_surfaces//mz "" contour] \
        [list "Reactions//Elastic lines" "qx along bars" Beams//Ground_qx "" diagram] \
        [list "Reactions//Elastic lines" "qy along bars" Beams//Ground_qy "" diagram] \
        [list "Reactions//Elastic lines" "qz along bars" Beams//Ground_qz "" diagram] \
        [list "Reactions//Elastic lines" qx Elastic_lines//qx |qx| vectors] \
        [list "Reactions//Elastic lines" qy Elastic_lines//qy |qy| vectors] \
        [list "Reactions//Elastic lines" qz Elastic_lines//qz |qz| vectors] \
        [list "Reactions//Elastic lines" All Elastic_lines//All |All| vectors] \
        [list "Reactions//Elastic lines" mx Elastic_lines//mx |mx| vectors] \
        [list "Reactions//Elastic lines" my Elastic_lines//my |my| vectors] \
        [list "Reactions//Elastic lines" mz Elastic_lines//mz |mz| vectors] \
        [list "Reactions//Elastic lines" "All moments" Elastic_lines//All_moments |All_moments| vectors] \
        [list Velocities vx Vx "" contour] \
        [list Velocities vy Vy "" contour] \
        [list Velocities vz Vz "" contour] \
        [list Accelerations ax Ax "" contour] \
        [list Accelerations ay Ay "" contour] \
        [list Accelerations az Az "" contour] \
        [list Contact Pressure Contact_Pressure "" contour] \
        [list Contact "Wear depth" Wear "" contour] \
        [list Plasticity "Equivalent plastic strain" Plastic_Strain "" contour] \
        [list "" Temperature Temperature "" contour] \
        [list "" Potential Potential "" contour] \
        [list Bars "Local axes" Beams//Local_axes All axes] \
        [list Bars "Axial force N" Beams//Axial_Force "" diagram] \
        [list Bars "Shear force Qy'" Beams//Y'_Shear "" diagram] \
        [list Bars "Shear force Qz'" Beams//Z'_Shear "" diagram] \
        [list Bars "Torsion T" Beams//Torsion "" diagram] \
        [list Bars "Bending moment My'" Beams//Y'_Moments "" diagram] \
        [list Bars "Bending moment Mz'" Beams//Z'_Moments "" diagram] \
        [list Shells "Local axes" Shells//Local_axes All axes] \
        [list "Shells//Membrane forces" Nx' Shells//Axial_Force {Nx' Sxx} contour] \
        [list "Shells//Membrane forces" Ny' Shells//Axial_Force {Ny' Syy} contour] \
        [list "Shells//Membrane forces" Nxy' Shells//Axial_Force {Nxy' Sxy} contour] \
        [list "Shells//Membrane forces" N1 Shells//N1 "" contour] \
        [list "Shells//Membrane forces" N2 Shells//N2 "" contour] \
        [list "Shells//Membrane forces" "Principal directions" Shells//Axial_Force All vectors] \
        [list "Shells//Moments" Mx' Shells//Moments {Mx' Sxx} contour] \
        [list "Shells//Moments" My' Shells//Moments {My' Syy} contour] \
        [list "Shells//Moments" Mxy' Shells//Moments {Mxy' Sxy} contour] \
        [list "Shells//Moments" M1 Shells//M1 "" contour] \
        [list "Shells//Moments" M2 Shells//M2 "" contour] \
        [list "Shells//Moments" "Principal directions" Shells//Moments All vectors] \
        [list "Shells//Shear forces" Qx' Shells//Shear Qx' contour] \
        [list "Shells//Shear forces" Qy' Shells//Shear Qy' contour] \
        [list "Shells//Shear forces" |Q| Shells//Shear |Shear| contour] \
        [list "Shells//Stresses, top face" "Von Mises" Shells//Von_Mises_Top "" contour] \
        [list "Shells//Stresses, top face" ${s}x' Shells//Stresses_Top {Sx' Sxx} contour] \
        [list "Shells//Stresses, top face" ${s}y' Shells//Stresses_Top {Sy' Syy} contour] \
        [list "Shells//Stresses, top face" ${t}xy' Shells//Stresses_Top {Txy' Sxy} contour] \
        [list "Shells//Stresses, top face" ${s}1 Shells//S1_Top "" contour] \
        [list "Shells//Stresses, top face" ${s}2 Shells//S2_Top "" contour] \
        [list "Shells//Stresses, bottom face" "Von Mises" Shells//Von_Mises_Bottom "" contour] \
        [list "Shells//Stresses, bottom face" ${s}x' Shells//Stresses_Bottom {Sx' Sxx} contour] \
        [list "Shells//Stresses, bottom face" ${s}y' Shells//Stresses_Bottom {Sy' Syy} contour] \
        [list "Shells//Stresses, bottom face" ${t}xy' Shells//Stresses_Bottom {Txy' Sxy} contour] \
        [list "Shells//Stresses, bottom face" ${s}1 Shells//S1_Bottom "" contour] \
        [list "Shells//Stresses, bottom face" ${s}2 Shells//S2_Bottom "" contour] \
        [list Membranes "Local axes (x': warp)" Membranes//Local_axes All axes] \
        [list Membranes "N1 (force per width)" Membranes//N1 "" contour] \
        [list Membranes "N2 (force per width)" Membranes//N2 "" contour] \
        [list Membranes "State (0 taut, 1 wrinkled, 2 slack)" Membranes//State "" contour] \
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
        [list "Solids//Strains" ${g}xy Solids//Gamma_xy "" contour] \
        [list "Solids//Strains" ${g}yz Solids//Gamma_yz "" contour] \
        [list "Solids//Strains" ${g}xz Solids//Gamma_xz "" contour] \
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
        [list "2D continuum//Strains" ${g}xy Gamma_xy "" contour] \
        [list "2D continuum//Strains" ${e}zz Strains Eps_zz contour] \
        [list "2D continuum//Strains" ${e}1 Eps_1 "" contour] \
        [list "2D continuum//Strains" ${e}2 Eps_2 "" contour] \
    ]
    if { ![Revolution] } {
        return $list
    }
    # a body of revolution: x is the radius, y the axis and z the hoop direction
    set th \u03b8 ;# theta
    set names [dict create ux "ux (radial)" uy "uy (axial)" \
        ${s}x "${s}r (radial)" ${s}y "${s}y (axial)" ${s}z "${s}$th (hoop)" ${t}xy ${t}ry ${s}1 "${s}1 (in the section)" ${s}2 "${s}2 (in the section)" \
        ${e}xx "${e}r (radial)" ${e}yy "${e}y (axial)" ${e}zz "${e}$th (hoop)" ${g}xy ${g}ry ${e}1 "${e}1 (in the section)" ${e}2 "${e}2 (in the section)"]
    set out [list]
    foreach entry $list {
        lassign $entry group label
        if { $group eq "Displacements" || [string match "2D continuum//*" $group] } {
            if { [dict exists $names $label] } {
                lset entry 1 [dict get $names $label]
            }
            lset entry 0 [string map {"2D continuum" "Revolution solids"} $group]
        }
        lappend out $entry
    }
    return $out
}

# Revolution tells whether the project is of a body of revolution.
proc femgo::post::Revolution { } {
    return [expr { ![catch { femgo::Value general dimension } dimension] && $dimension eq "revolution" }]
}

# Analyses are the analyses of the results loaded (the local axes, the same in all of them, are in one of their own that is
# not shown as such), and Steps the steps of one.
proc femgo::post::Analyses { } {
    return [lsearch -all -inline -not -exact [GiD_Info postprocess get all_analysis] Local_axes]
}

proc femgo::post::Steps { analysis } {
    return [GiD_Info postprocess get all_steps $analysis]
}

# AxesStep is the step with those local axes, which is the length to draw their arrows with; "" when the results do not
# have them (those of calculations before 0.21).
proc femgo::post::AxesStep { result } {
    if { [lsearch -exact [GiD_Info postprocess get all_analysis] Local_axes] < 0 } {
        return ""
    }
    foreach step [Steps Local_axes] {
        if { $result in [GiD_Info postprocess get results_list Display_Vectors Local_axes $step] } {
            return $step
        }
    }
    return ""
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
    if { $analysis eq $wanted || $analysis eq "" } {
        set analysis $wanted
        set step $wantedStep
        return
    }
    # another analysis is drawn with the same factor (a shape and the displacements have each their own)
    set was [expr { [catch { Shape } shape] ? "" : $shape }]
    set analysis $wanted
    set step $wantedStep
    variable factor
    if { [Shape] ne $was } {
        Start
    } elseif { $was ne "Mode" && [string is double -strict $factor] } {
        Rescale $factor
    }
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
# the group Other. A component that is only noise beside the others of its kind (uz of a plane model) is left out, but
# for the forces of the bars and the rotations, which are all shown: a torsion of 0 is a result too. They are the same for all the steps of
# an analysis, looked at in its last one (that of a transient or a path, where the first may be all zeros), and kept until
# other results are read.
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
        Shells//Axial_Force - Shells//Shear - Shells//N1 - Shells//N2 { return shell-forces }
        Shells//Moments - Shells//M1 - Shells//M2 { return shell-moments }
        Shells//Stresses_Top - Shells//S1_Top - Shells//S2_Top - Shells//Von_Mises_Top { return shell-top }
        Shells//Stresses_Bottom - Shells//S1_Bottom - Shells//S2_Bottom - Shells//Von_Mises_Bottom { return shell-bottom }
        Membranes//N1 - Membranes//N2 { return membrane-forces }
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
        if { $view eq "axes" } {
            if { [AxesStep $result] ne "" } {
                lappend items $entry
                lappend peaks 1.0
                dict set largest [Kin $result] 1.0
            }
            continue
        }
        if { ![dict exists $have $result] } {
            continue
        }
        dict set known $result 1
        set components [dict get $have $result]
        if { $component eq "" } {
            set component [lindex $components 0]
        } elseif { $component ne "All" } {
            set there ""
            foreach name $component {
                if { $there eq "" && $name in $components } {
                    set there $name
                }
            }
            if { $there eq "" } {
                continue
            }
            set component $there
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
    # the three rotations of a 3D model, though they are 0 (a plane frame has no torsion, and only rz)
    set space [expr { [dict exists $have Beams//Torsion] || [dict exists $have Shells//Axial_Force] }]
    foreach item $items peak $peaks {
        set result [lindex $item 2]
        set most [dict get $largest [Kin $result]]
        if { $most == 0 || $peak > 1e-8 * $most || [string match bar-* [Kin $result]] || ($space && $result eq "Rotations") } {
            lappend kept $item
        }
    }
    foreach result [dict keys $have] {
        if { ![dict exists $known $result] && ![string match *Rotations $result] && ![string match Diagrams//* $result] } {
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
    if { $view eq "axes" } { ;# alone: not over the contours or the vectors drawn before
        GiD_Process Mescape Results Geometry NoResults escape
    }
    variable deformed
    if { $deformed } {
        GiD_Process {*}$select Geometry Deformation [Shape] [Factor] escape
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
            # GiD draws a scalar diagram in the plane of the screen, to a side that depends on the view: the forces that
            # have a side of the bar are drawn as vectors (the moments towards the fibre in tension)
            set factor [GiD_Info postprocess get cur_diagram_factor $result $component $analysis $last]
            set drawn 0
            foreach {vector signed} [Diagram $result] { ;# its component with the force and its sign
                if { !$drawn && ![catch { GiD_Info postprocess get components_list line_diagram_vector $vector $analysis $step } there] && $signed in $there } {
                    GiD_Process {*}$select LineDiagram VectorDiagram $vector $signed $factor
                    set drawn 1
                }
            }
            if { !$drawn } {
                GiD_Process {*}$select LineDiagram ScalarDiagram $result $component $factor
            }
        }
        vectors {
            set factor ""
            if { [string match *Reactions* $result] || [string match Elastic_lines//* $result] } {
                # the longest arrow, a twelfth of the diagonal of the model (GiD draws those of one component far longer)
                set largest [Largest $result $analysis $last]
                if { $largest > 0 && [Diagonal] > 0 } {
                    set factor [expr { [Diagonal] / 12.0 / $largest }]
                }
            }
            if { $factor eq "" } {
                set factor [GiD_Info postprocess get cur_vector_factor Display_Vectors $result $analysis $last]
            }
            GiD_Process {*}$select DisplayVectors $result $component $factor
        }
        axes { ;# x red, y green, z blue: the colours of GiD
            set length [AxesStep $result]
            GiD_Process Mescape Results AnalysisSel Local_axes $length DisplayVectors $result $component $length
        }
    }
    GiD_Process escape escape escape
    GiD_Redraw
}

# Diagram is the result with the vectors of the diagram of a force of the bars and its component, if it has one, and then
# those of the calculations before 0.21.
proc femgo::post::Diagram { result } {
    switch -- $result {
        Beams//Axial_Force { return {Diagrams//N N} }
        Beams//Torsion { return {Diagrams//T T} }
        Beams//Ground_qx { return {Diagrams//Ground_qx qx} }
        Beams//Ground_qy { return {Diagrams//Ground_qy qy} }
        Beams//Ground_qz { return {Diagrams//Ground_qz qz} }
        Beams//Y'_Shear { return {Diagrams//Qy' Qy' Diagrams//Vy |Vy|} }
        Beams//Z'_Shear { return {Diagrams//Qz' Qz' Diagrams//Vz |Vz|} }
        Beams//Y'_Moments { return {Diagrams//My' My' Diagrams//My |My|} }
        Beams//Z'_Moments { return {Diagrams//Mz' Mz' Diagrams//Mz |Mz|} }
    }
    return ""
}

# Shape is the result that deforms the geometry: the mode of a mode or buckling shape, else the displacements.
proc femgo::post::Shape { } {
    return [expr { [Components Mode] ne "" ? "Mode" : "Displacements" }]
}

# Auto is the factor of the deformation that GiD chooses for the analysis: its largest displacement (of the last step)
# drawn as a tenth of the diagonal of the model. It is calculated here, as GiD does: GiD gives the factor drawn once a
# deformation is drawn, and 1 for some analyses that are not the one shown.
proc femgo::post::Auto { } {
    variable analysis
    variable autos
    if { [dict exists $autos $analysis] } {
        return [dict get $autos $analysis]
    }
    set auto 1.0
    set diagonal [Diagonal]
    set largest [Largest [Shape] $analysis [lindex [Steps $analysis] end]]
    if { $largest > 0 && $diagonal > 0 } {
        set auto [expr { 0.1 * $diagonal / $largest }]
    }
    dict set autos $analysis $auto
    return $auto
}

# Diagonal is the diagonal of the model.
proc femgo::post::Diagonal { } {
    lassign [GiD_Info bounding_box] x1 y1 z1 x0 y0 z0
    return [expr { sqrt(($x1 - $x0) ** 2 + ($y1 - $y0) ** 2 + ($z1 - $z0) ** 2) }]
}

# Largest is the largest modulus of a vector of the nodes.
proc femgo::post::Largest { result analysis step } {
    set largest 0.0
    if { ![catch { GiD_Result get -array [list $result $analysis $step] } got] } {
        set columns [lindex [lindex $got 3] 1]
        foreach x [lindex $columns 0] y [lindex $columns 1] z [lindex $columns 2] {
            set sum 0.0
            foreach v [list $x $y $z] {
                if { [string is double -strict $v] && abs($v) < 1e38 } { ;# -3.4e38: no value there
                    set sum [expr { $sum + $v * $v }]
                }
            }
            set largest [expr { max($largest, sqrt($sum)) }]
        }
    }
    return $largest
}

# Start is the scale that the deformation begins with: the true size of the displacements, but GiD's for a mode or a
# buckling shape, which has no size of its own.
proc femgo::post::Start { } {
    if { [Shape] eq "Mode" } {
        variable scale 1.0
    } else {
        Rescale 1
    }
    Factor
}

# Rescale takes the scale that gives a factor; the slider reaches it, beyond its end too.
proc femgo::post::Rescale { factor } {
    variable scale
    variable w
    set auto [Auto]
    set scale [expr { $auto > 0 ? double($factor) / $auto : 1.0 }]
    catch {
        if { $scale > [$w.scale.slider cget -to] } {
            $w.scale.slider configure -to [expr { ceil($scale) }]
        }
    }
}

# Amplified takes the scale of GiD: the largest displacement drawn as a tenth of the diagonal of the model.
proc femgo::post::Amplified { } {
    variable scale 1.0
    Factor
    Again
}

# Factor is the factor of the deformation drawn: the scale of the slider times GiD's.
proc femgo::post::Factor { } {
    variable scale
    variable factor
    set factor [format %.4g [expr { $scale * [Auto] }]]
    return $factor
}

# Scaled: the slider of the scale moved; the drawing follows it once the slider rests a moment.
proc femgo::post::Scaled { args } {
    variable redraw
    variable playing
    variable factor
    catch { set factor [format %.4g [expr { $::femgo::post::scale * [Auto] }]] }
    after cancel $redraw
    if { $playing eq "" } {
        set redraw [after 150 femgo::post::Again]
    }
}

# Typed: a factor was typed (1: the true size of the displacements); the slider takes it, beyond its end too.
proc femgo::post::Typed { } {
    variable factor
    set auto [Auto]
    if { ![string is double -strict $factor] || $factor < 0 || $auto <= 0 } {
        Factor
        return
    }
    Rescale $factor
    Again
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

# Animate starts or stops the animation of the analysis chosen, with what is drawn, from where its slider is (from the
# start when it is at the end and does not loop).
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
    variable position
    variable loop
    if { $position >= [Length] - 1 && !$loop } {
        set position 0
    }
    if { $kind eq "shape" } {
        variable shown
        variable shapeOf [Shape]
        variable base [Factor]
        if { $shown eq "" } {
            Show $shapeOf |$shapeOf| contour
        }
    }
    Frame $kind
}

# Length is how many positions the animation has: the steps, or the frames of a swing.
proc femgo::post::Length { } {
    variable analysis
    if { [Animated] eq "shape" } {
        return [Swing]
    }
    return [expr { max(1, [llength [Steps $analysis]]) }]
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

# Draw draws the position of the animation: a step, or the shape swung that far.
proc femgo::post::Draw { kind } {
    variable position
    variable analysis
    variable step
    if { $kind eq "shape" } {
        variable base
        variable shapeOf
        set f [expr { $base * sin(2.0 * acos(-1) * $position / [Swing]) }]
        GiD_Process Mescape Results AnalysisSel $analysis $step Geometry Deformation $shapeOf $f escape escape escape
        GiD_Redraw
    } else {
        set step [lindex [Steps $analysis] $position]
        Again
    }
}

# Frame draws the position of the animation and asks for the next; without Loop it stops at the end (a shape swings
# once and is left still, the steps stay at the last).
proc femgo::post::Frame { kind } {
    variable playing
    variable position
    variable loop
    after cancel $playing
    set playing ""
    set n [Length]
    if { $position >= $n } {
        if { !$loop } {
            set position [expr { $kind eq "shape" ? 0 : $n - 1 }]
            Stop
            UpdateSlider $position
            return
        }
        set position 0
    }
    Draw $kind
    UpdateSlider $position
    incr position
    set playing [after [expr { $kind eq "shape" ? 50 : 120 }] [list femgo::post::Frame $kind]]
    UpdateButtons
}

# Moved: the slider of the animation was moved by hand: the animation stops and draws there.
proc femgo::post::Moved { value } {
    variable position
    variable playing
    variable redraw
    set at [expr { int(round($value)) }]
    if { $playing ne "" } {
        after cancel $playing
        set playing ""
    } elseif { $at == $position } {
        return
    }
    set position $at
    set kind [Animated]
    if { $kind eq "" } {
        return
    }
    if { $kind eq "shape" } {
        variable shapeOf [Shape]
        variable base [Factor]
    }
    after cancel $redraw
    set redraw [after 60 [list femgo::post::DrawAt $kind]]
}

proc femgo::post::DrawAt { kind } {
    Draw $kind
    UpdateButtons
}

# UpdateSlider puts the slider of the animation at a position without telling Moved.
proc femgo::post::UpdateSlider { at } {
    variable w
    if { [info commands winfo] eq "" || ![winfo exists $w] } {
        return
    }
    $w.anim.slider configure -command {}
    $w.anim.slider set $at
    $w.anim.slider configure -command femgo::post::Moved
}

# Graphable: the item drawn last can be followed in time, when the analysis has several steps and the result is on the
# nodes (those of the bars and the shells are on their elements).
proc femgo::post::Graphable { } {
    variable shown
    lassign $shown result component view
    return [expr { [Animated] eq "steps" && $shown ne "" && $component ne "All"
        && ![string match Beams//* $result] && ![string match Shells//* $result]
        && ![string match Membranes//* $result] }]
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
    variable position 0
    variable autos [dict create]
    Start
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
            -command { femgo::post::UpdateButtons; if { $::femgo::post::playing eq "" } { femgo::post::Again } }
        grid $w.top.deformed - -sticky w -padx 2 -pady {2 0}
        ttk::frame $w.scale
        ttk::label $w.scale.label -text [= "Scale"]
        ttk::scale $w.scale.slider -from 0 -to [expr { max(3, ceil($::femgo::post::scale)) }] -variable ::femgo::post::scale -command femgo::post::Scaled
        ttk::entry $w.scale.factor -textvariable ::femgo::post::factor -width 9
        bind $w.scale.factor <Return> femgo::post::Typed
        ttk::button $w.scale.auto -text [= "Auto"] -width 5 -command femgo::post::Amplified
        grid $w.scale.label $w.scale.slider $w.scale.factor $w.scale.auto -sticky ew -padx 2 -pady {0 4}
        grid columnconfigure $w.scale 1 -weight 1
        grid configure $w.top.analysis $w.top.step -sticky ew
        grid columnconfigure $w.top 1 -weight 1
        bind $w.top.analysis <<ComboboxSelected>> { femgo::post::Stop; femgo::post::Select $::femgo::post::analysis; femgo::post::Fill; femgo::post::Again }
        bind $w.top.step <<ComboboxSelected>> { femgo::post::Stop; femgo::post::Fill; femgo::post::Again }

        ttk::treeview $w.tree -show tree -selectmode browse -yscrollcommand [list $w.scroll set]
        ttk::scrollbar $w.scroll -orient vertical -command [list $w.tree yview]
        bind $w.tree <<TreeviewSelect>> femgo::post::Picked

        ttk::frame $w.anim
        ttk::label $w.anim.label -text [= "Animation"]
        ttk::scale $w.anim.slider -from 0 -to 1 -command femgo::post::Moved
        ttk::checkbutton $w.anim.loop -text [= "Loop"] -variable ::femgo::post::loop
        grid $w.anim.label $w.anim.slider $w.anim.loop -sticky ew -padx 2 -pady {4 0}
        grid columnconfigure $w.anim 1 -weight 1
        ttk::frame $w.buttons
        ttk::button $w.buttons.animate -text [= "Animate"] -command femgo::post::Animate
        ttk::button $w.buttons.graph -text [= "Graph"] -command femgo::post::Graph
        ttk::button $w.buttons.summary -text [= "Summary"] -command femgo::post::Summary
        grid $w.buttons.animate $w.buttons.graph $w.buttons.summary -sticky ew -padx 1 -pady 4
        grid columnconfigure $w.buttons {0 1 2} -weight 1 -uniform b
        bind $w <Destroy> {+if { "%W" eq $::femgo::post::w } { femgo::post::Stop } }

        grid $w.head - -sticky ew -pady {2 0}
        grid $w.top - -sticky ew
        grid $w.scale - -sticky ew
        grid $w.tree $w.scroll -sticky nsew
        grid $w.anim - -sticky ew
        grid $w.buttons - -sticky ew
        grid rowconfigure $w 3 -weight 1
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
    set kind [Animated]
    if { $kind eq "" } {
        $w.anim.slider state disabled
        $w.anim.loop state disabled
    } else {
        $w.anim.slider state !disabled
        $w.anim.loop state !disabled
        $w.anim.slider configure -to [expr { [Length] - 1 }]
        if { $playing eq "" && $kind eq "steps" } { ;# at the step chosen
            variable analysis
            variable step
            variable position [expr { max(0, [lsearch -exact [Steps $analysis] $step]) }]
            UpdateSlider $position
        }
    }
    foreach part [list $w.scale.slider $w.scale.factor $w.scale.auto] {
        $part state [expr { $::femgo::post::deformed ? "!disabled" : "disabled" }]
    }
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

# SummaryFile is the file of the summary of the calculation (before 0.20, the log).
proc femgo::post::SummaryFile { } {
    set model [GiD_Info Project ModelName]
    if { [file extension $model] eq ".gid" } {
        set model [file rootname $model]
    }
    set log [file join $model.gid [file tail $model].summary]
    if { ![file exists $log] } {
        set log [file rootname $log].log
    }
    return $log
}

# Summary shows the summary that femgo wrote at the end of the calculation, in <project>.summary.
proc femgo::post::Summary { } {
    set log [SummaryFile]
    if { [catch { set f [open $log r]; fconfigure $f -encoding utf-8; set text [read $f]; close $f }] } {
        WarnWin [= "There is no summary of the calculation: %s" $log]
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
