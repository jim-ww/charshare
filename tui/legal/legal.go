// Package legal has copies of the project's licenses, as Go can't embed files
// from other folders.
package legal

import _ "embed"

//go:embed LICENSE
var License string

//go:embed LICENSE-ASSETS
var AssetsLicense string
