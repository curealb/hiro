//go:build !linux && !darwin && !windows

package analysis

// Unknown memory sizes use the smaller default.
func agentMemoryBytes() uint64 { return 0 }
