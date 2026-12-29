package restore

import (
	"testing"
)

func TestFormatMySQLDefaultsFile(t *testing.T) {
	cases := []struct {
		name string
		pw   string
		want string
	}{
		{
			name: "special_shell_chars",
			pw:   `s3cr3t!'"$&;`,
			want: "[client]\npassword=\"s3cr3t!'\\\"$&;\"\n",
		},
		{
			name: "backslashes_quotes_hash_spaces",
			pw:   `p\a"ss #word; end`,
			want: "[client]\npassword=\"p\\\\a\\\"ss #word; end\"\n",
		},
		{
			name: "empty_password",
			pw:   "",
			want: "[client]\npassword=\"\"\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FormatMySQLDefaultsFile(tc.pw)
			if err != nil {
				t.Fatalf("FormatMySQLDefaultsFile(%q): %v", tc.pw, err)
			}
			if got != tc.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

func TestFormatMySQLDefaultsFileRejectsControlChars(t *testing.T) {
	for _, bad := range []string{"a\x00b", "a\nb", "a\rb"} {
		if _, err := FormatMySQLDefaultsFile(bad); err == nil {
			t.Errorf("expected error for password containing control char %q", bad)
		}
	}
}
