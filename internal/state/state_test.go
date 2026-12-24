package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto-home")
	t.Setenv("KOTO_HOME", home)

	if err := EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}
	if got := Home(); got != home {
		t.Fatalf("Home() = %q, want %q", got, home)
	}

}

func TestDefaultHomeIsVarLibKoto(t *testing.T) {
	t.Setenv("KOTO_HOME", "")
	if got := Home(); got != "/var/lib/koto" {
		t.Fatalf("default Home() = %q, want /var/lib/koto", got)
	}
}

func TestEnsureHomePerms(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto")
	t.Setenv("KOTO_HOME", home)
	if err := EnsureHome(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"", "images", "vms", "kernels", "jailer"} {
		info, err := os.Stat(filepath.Join(home, d))
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s perms %v err %v, want 0700", d, info.Mode().Perm(), err)
		}
	}
}
