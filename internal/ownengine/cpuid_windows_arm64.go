package ownengine

// The engine is not for ARM, which the setup says before it asks for this.
func cpuid(uint32) (eax, ebx, ecx, edx uint32) { return }
