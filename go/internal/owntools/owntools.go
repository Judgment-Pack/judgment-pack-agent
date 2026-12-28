// Package owntools holds the mark the package puts on a tool it declares itself beside a host's tools, such as the
// delegation coordinator's delegate_tasks (ADR-0033, #470): the host's tool hooks hold none of its calls. The package is
// internal, so a host cannot name the mark or put it on a tool of its own.
package owntools

// Mark is the type of the one mark there is.
type Mark struct{ _ byte }

// Package is the mark.
var Package = &Mark{}
