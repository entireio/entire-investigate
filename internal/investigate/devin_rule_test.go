package investigate

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDevinWriteRule(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/home/jo/my repo/.git/x", "C:/Users/Jörg/a-b_c/.git/x"} {
		require.Contains(t, devinWriteRule(path), `"Write(`+path+`/**)"`)
	}
	for _, path := range []string{"/a*b", "/a?b", "/a[b]", "/a{b}", `/a"b`, `/a\b`, "/a(b)", "/a\nb", "~/a", "/a!b"} {
		rule := devinWriteRule(path)
		require.NotContains(t, rule, "Write(", path)
		require.NotContains(t, rule, "\n", path)
	}
}
