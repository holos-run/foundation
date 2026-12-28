// Package foundation has the license of this repository, which goes into every
// package that is made here.
package foundation

import _ "embed"

// License is the text of the license.
//
//go:embed LICENSE
var License []byte

// Notice names the copyright holder, as the license asks of every copy.
//
//go:embed NOTICE
var Notice []byte
