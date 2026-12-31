# Runs femgo::WriteCalculationFile of the problemtype with the commands of GiD that it uses imitated, on a portal frame.
#   tclsh gid_mock.tcl <problemtype folder> <tree.xml> <project folder>/<name>.dat
lassign $argv problemtype treefile datfile

proc = { text args } { return [format $text {*}$args] }
proc WarnWin { text } { puts stderr $text }
proc format_xpath { pattern args } {
    set quoted [list]
    foreach a $args { lappend quoted "\"$a\"" }
    return [format $pattern {*}$quoted]
}
proc get_domnode_attribute { node name } { return [$node @$name] }
namespace eval GidUtils {}
proc GidUtils::IsTkDisabled { } { return 1 }
proc GidUtils::OpenWindow { args } { }
proc GiD_RegisterEvent { args } { }

set f [open $treefile r]; fconfigure $f -encoding utf-8; set ::tree [read $f]; close $f

# the root of the tree: only what femgo.tcl asks of it
proc root { method args } {
    switch -- $method {
        asXML { return $::tree }
        selectNodes {
            set xpath [lindex $args 0]
            if { $xpath eq "//condition/group" } {
                set out [list]
                foreach {- name} [regexp -all -inline {<group n="([^"]*)"} $::tree] {
                    set handle "group:$name"
                    proc $handle { attr } [list return $name]
                    lappend out $handle
                }
                return $out
            }
            return ""
        }
    }
}
namespace eval customlib {}
proc customlib::GetBaseRoot { } { return root }
namespace eval gid_groups_conds { variable doc 1 }

# the mesh: the portal frame of three bars
set ::nodes {5 {0 0 0} 7 {0 0 3} 9 {4 0 3} 20 {4 0 0}}
set ::elements {11 {Linear 2 5 7} 12 {Linear 2 7 9} 13 {Linear 2 20 9}}
set ::groups {Frame {nodes {5 7 9 20} elements {11 12 13}} {Base supports} {nodes {5 20} elements {}} Top {nodes 7 elements {}}}

proc GiD_Info { args } {
    if { $args eq "Mesh NumElements" } { return [dict size $::elements] }
    error "GiD_Info $args"
}
proc GiD_Mesh { what kind args } {
    switch -- $what {
        list { return [dict keys $::elements] }
        get { return [list 0 {*}[dict get $::elements [lindex $args 0]]] }
    }
}
proc GiD_Groups { what args } {
    if { $what eq "list" } { return [dict keys $::groups] }
    return [dict exists $::groups [lindex $args 0]]
}
proc GiD_EntitiesGroups { what group kind } { return [dict get $::groups $group $kind] }
proc GiD_WriteCalculationFile { what args } {
    switch -- $what {
        init { set ::out [open [lindex $args 0] w]; fconfigure $::out -translation lf }
        puts { puts $::out [lindex $args 0] }
        coordinates {
            foreach {id p} $::nodes { puts -nonewline $::out [format [lindex $args 0] $id {*}$p] }
        }
        end { close $::out }
    }
}

source [file join $problemtype femgo.tcl]
GiD_Event_InitProblemtype $problemtype
set result [femgo::AfterWriteCalculationFile $datfile 0]
if { $result ne "" } {
    puts stderr "AfterWriteCalculationFile: $result"
    exit 1
}
