package webhook

import "testing"

func TestNewRedactor(t *testing.T) {
	tests := []struct {
		name    string
		secrets []string
		in      string
		want    string
	}{
		{"known secret", []string{"whk_supersecretvalue123"}, "key whk_supersecretvalue123 attached", "key [redacted] attached"},
		{"every occurrence", []string{"sk_abcdef123456"}, "sk_abcdef123456 and sk_abcdef123456", "[redacted] and [redacted]"},
		{"multiple secrets", []string{"whk_first_secret_aaa", "whsec_second_secret_bbb"}, "a=whk_first_secret_aaa b=whsec_second_secret_bbb", "a=[redacted] b=[redacted]"},
		{"regex-special literal", []string{"a.b*c(secret)+value"}, "leak a.b*c(secret)+value here", "leak [redacted] here"},
		{"regex-special no false match", []string{"a.b*c(secret)+value"}, "axbYcsecretZvalue", "axbYcsecretZvalue"},
		{"ignores short secrets", []string{"", "ab"}, "ordinary text ab here", "ordinary text ab here"},
		{"structural backstop", []string{"whk_the_configured_key_xyz"}, "other key whk_someOtherLeakedToken99", "other key [redacted]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newRedactor(tt.secrets)(tt.in); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRedactWellKnown(t *testing.T) {
	tests := []struct{ in, want string }{
		{"token whk_AbC123_def-456 end", "token [redacted] end"},
		{"secret whsec_MFRActualSecret done", "secret [redacted] done"},
		{"authorization: Bearer abc.def-ghi_123", "authorization: Bearer [redacted]"},
		{"nothing sensitive, just prose", "nothing sensitive, just prose"},
	}
	for _, tt := range tests {
		if got := redactWellKnown(tt.in); got != tt.want {
			t.Errorf("redactWellKnown(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
