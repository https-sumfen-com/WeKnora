package types

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestWorkspaceCannotClaimPlatformProvenance(t *testing.T) {
	input := &TenantSandboxConfig{PlatformManaged: true, PlatformDefaultEnabled: true,
		PlatformSkills: []PlatformSandboxSkill{{Name: "injected"}}}
	out := MergeSandboxConfigForUpdate(input, nil)
	require.False(t, out.PlatformManaged)
	require.False(t, out.PlatformDefaultEnabled)
	require.Empty(t, out.PlatformSkills)
}

func TestManagedSandboxResponseHidesPlatformConnection(t *testing.T) {
	input := &TenantSandboxConfig{PlatformManaged: true, Docker: &DockerSandboxConfig{
		Host: "tcp://172.16.1.132:2376", TLSCertPath: "/run/platform-tls", Image: "sandbox@sha256:abc"}}
	out := SandboxConfigForResponse(input, true)
	require.Empty(t, out.Docker.Host)
	require.Empty(t, out.Docker.TLSCertPath)
	require.Equal(t, "sandbox@sha256:abc", out.Docker.Image)
	require.NotEmpty(t, input.Docker.Host)
}
