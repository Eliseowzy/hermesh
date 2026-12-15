package owner

import "testing"

// TestImportProjectID: a project added for an imported conversation's folder is named after it,
// as a project id may be, and not as one taken.
func TestImportProjectID(t *testing.T) {
	taken := map[string]bool{"web": true, "web-2": true}
	for dir, want := range map[string]string{
		"/Users/a/code/Web":         "web-3",
		"/Users/a/code/My App":      "my-app",
		"/Users/a/code/.dotfiles":   "dotfiles",
		"/Users/a/code/工作":          "工作",
		"/Users/a/scratch":          "project",
		"/Users/a/code/data_v2.1-x": "data_v2.1-x",
	} {
		if got := importProjectID(dir, true, taken); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
	// A machine from before names in any script takes none.
	if got := importProjectID("/Users/a/code/工作", false, taken); got != "project" {
		t.Errorf("on an older machine: %q", got)
	}
}
