package types

// PlatformSandboxHeadID belongs only to tenant zero (the platform). Execution
// always materializes a separate configuration in the caller's workspace.
const PlatformSandboxHeadID = "cd348c6a-a5da-44c2-91d8-f8f845de446b"

// PlatformSandboxSkill is an instruction-only skill baked into the immutable
// base image. It deliberately has no credentials, mutable bundle or install job.
type PlatformSandboxSkill struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
}
