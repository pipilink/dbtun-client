//go:build devkeys

package region

import "testing"

func TestDevBuildHasDevKeys(t *testing.T) {
	if !DevBuild() {
		t.Fatal("devkeys build without development keys")
	}
	for _, r := range []string{"ru", "global"} {
		k, err := For(r)
		if err != nil || k == nil || !k.Dev() || k.Region != r {
			t.Fatalf("%s: %v %v", r, k, err)
		}
	}
}
