package extractor

import "testing"

func TestSharePasscode(t *testing.T) {
	const link = "https://pan.baidu.com/s/1AbCdEfGh"
	tests := []struct{ raw, url, want string }{
		{"标题\n" + link + "、提取码Ab12", link, "Ab12"},
		{link + "?pwd=Z9A0\n提取码：Ab12", link + "?pwd=Z9A0", "Z9A0"},
		{link + "\n访问码：A234B6789", link, ""},
		{link + "、https://pan.baidu.com/s/1HgFeDcBa 提取码Ab12", link, ""},
	}
	for _, tt := range tests {
		if got := SharePasscode(tt.raw, tt.url); got != tt.want {
			t.Errorf("SharePasscode(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
