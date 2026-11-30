// Package stencilsource builds the stencil seed pass's source and finds a stencil's shipped default by its stamp.
// It reads git only through fabric's path-taking reads.
// It sits above fabric, so the many importers of internal/stencilstore never reach fabric.
package stencilsource
