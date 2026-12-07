// Package appdir names the directory ghst and ghrv keep their files in,
// under the user's config, cache, and state directories.
package appdir

// Name is the directory's name.
// The config, the cache, and the state MUST all use it,
// so that the programs agree on where each lives.
const Name = "gh-tuis"
