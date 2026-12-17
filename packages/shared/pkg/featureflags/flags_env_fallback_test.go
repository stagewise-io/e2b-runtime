package featureflags

import (
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/launchdarkly/go-sdk-common/v3/ldvalue"
	"github.com/launchdarkly/go-server-sdk/v7/testhelpers/ldtestdata"
	"github.com/stretchr/testify/require"
)

// envFallbackFlags are bool flags whose offline fallback a cell without
// LaunchDarkly sets through the environment.
var envFallbackFlags = map[string]struct {
	flag BoolFlag
	env  string
}{
	"fs-only-resume-api":           {flag: FsOnlyResumeAPIFlag, env: "FS_ONLY_RESUME_API"},
	"build-envd-memory-protection": {flag: BuildEnvdMemoryProtection, env: "BUILD_ENVD_MEMORY_PROTECTION"},
}

func TestBoolFlagEnvFallback(t *testing.T) {
	t.Parallel()

	// Flags register their offline defaults during package initialization. A
	// subprocess tests the actual declaration, not a copy constructed after Setenv.
	if name := os.Getenv("TEST_ENV_FALLBACK_FLAG"); name != "" {
		want, err := strconv.ParseBool(os.Getenv("TEST_ENV_FALLBACK_EXPECTED"))
		require.NoError(t, err)
		flag := envFallbackFlags[name].flag
		require.Equal(t, want, flag.Fallback())

		client, err := NewClientWithDatasource(launchDarklyOfflineStore)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, client.Close(t.Context())) })
		require.Equal(t, want, client.BoolFlag(t.Context(), flag))

		// An evaluated flag still wins over the environment fallback.
		data := ldtestdata.DataSource()
		data.Update(data.Flag(flag.Key()).ValueForAll(ldvalue.Bool(!want)))
		remote, err := NewClientWithDatasource(data)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, remote.Close(t.Context())) })
		require.Equal(t, !want, remote.BoolFlag(t.Context(), flag))

		return
	}

	executable, err := os.Executable()
	require.NoError(t, err)
	for name, entry := range envFallbackFlags {
		for _, tc := range []struct {
			name  string
			value string
			set   bool
			want  bool
		}{
			{name: "unset"},
			{name: "empty", set: true},
			{name: "enabled", set: true, value: "true", want: true},
			{name: "disabled", set: true, value: "false"},
			{name: "invalid stays disabled", set: true, value: "enable"},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestBoolFlagEnvFallback$")
				cmd.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool {
					return strings.HasPrefix(variable, entry.env+"=") ||
						strings.HasPrefix(variable, "TEST_ENV_FALLBACK_")
				})
				cmd.Env = append(cmd.Env,
					"TEST_ENV_FALLBACK_FLAG="+name,
					"TEST_ENV_FALLBACK_EXPECTED="+strconv.FormatBool(tc.want))
				if tc.set {
					cmd.Env = append(cmd.Env, entry.env+"="+tc.value)
				}
				output, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", output)
			})
		}
	}
}
