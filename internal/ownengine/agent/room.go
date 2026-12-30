package agent

// KeepFree is what the engine leaves free on Windows' disk, in bytes.
const KeepFree = 1 << 30

// Disk is the file system the engine is on; nil where it is not looked after.
type Disk interface {
	// Leave has it take no more than there is room for on Windows: free is what is free there, file the
	// size of the file this disk is in. runs tells whether the engine does,
	// and has for a while.
	Leave(free, file int64, runs bool) error
	ReadOnly() bool
	// Used is how much of it is taken, in bytes; 0 where that is not known.
	Used() int64
}

// spare is what is still left then for the engine to start, and to be cleaned up.
const spare = 128 << 20

// room is how much more may be written, in bytes: what Windows has, and what the file has within it
// since something was deleted. Not all of that can be used again. An engine that only starts may
// take what is kept from the containers.
func room(free, file, used int64, runs bool) int64 {
	if !runs {
		return max(0, free-spare) + max(0, file-used)*9/10
	}
	return max(0, free-KeepFree) + max(0, file-used-512<<20)*9/10
}
