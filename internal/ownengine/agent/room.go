package agent

// KeepFree is what the engine leaves free on Windows' disk, in bytes.
const KeepFree = 1 << 30

// Disk is the file system the engine is on; nil where it is not looked after.
type Disk interface {
	// Leave has it take no more than there is room for on Windows: free is what is free there, file the
	// size of the file this disk is in.
	Leave(free, file int64) error
	ReadOnly() bool
}

// room is how much more may be written, in bytes: what Windows has, and what the file has within it
// since something was deleted. Not all of that can be used again.
func room(free, file, used int64) int64 {
	return max(0, free-KeepFree) + max(0, file-used-512<<20)*9/10
}
