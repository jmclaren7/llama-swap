package modeldl

// DiskFree is the space an unprivileged process may still use on the disk
// that holds dir. It reports false where that cannot be told.
func DiskFree(dir string) (free uint64, ok bool) { return diskFree(dir) }
