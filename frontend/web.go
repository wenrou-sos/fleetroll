package frontend

import "embed"

// Files contains the dependency-free operational interface served by FleetRoll.
//
//go:embed index.html styles.css app.js
var Files embed.FS
