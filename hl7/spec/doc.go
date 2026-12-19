// Package spec provides HL7 version 2 dictionary data — segments, fields,
// data types, components, and coded tables — for versions 2.3 through 2.5.1,
// embedded in the binary so nothing is read from disk or the network.
//
// [Load] returns the [Dictionary] for a shipped version and [Versions] lists
// them. A loaded dictionary is decoded once and shared by every caller, so it
// is immutable: nothing in this package writes to it after loading, and
// callers must not either.
//
// [Layer] is the lookup contract a dictionary satisfies, and [Resolver]
// stacks layers so a later site-specific layer can shadow the shipped base
// without modifying it. Only the embedded base layer ships today.
//
// [DetectVersion] and [ForMessage] read MSH-12 from a parsed [hl7.Message]
// and pick the dictionary it declares, falling back to 2.5.1 with a
// diagnostic when the declared version is missing or not shipped.
//
// The package depends only on the Go standard library (and the sibling hl7
// package, which does too). To confirm that nothing else crept in:
//
//	go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./hl7/spec
//
// prints only packages from this module.
//
// The embedded data is generated from github.com/fernandojsg/hl7-dictionary
// (MIT) by tools/gendict; see data/NOTICE.md for attribution and provenance.
package spec
