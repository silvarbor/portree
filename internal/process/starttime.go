package process

import "errors"

// ErrNoProcess reports that no running process has the PID. A process that has
// ended but was not yet collected by its parent counts as ended.
var ErrNoProcess = errors.New("no such process")
