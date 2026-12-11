package media

import (
	"encoding/json"
	"os"
	"testing"
)

func TestMobileShareRouting(t *testing.T) {
	data, err := os.ReadFile("../../test/share-links.json")
	if err != nil {
		t.Fatal(err)
	}
	var links map[string]string
	if err := json.Unmarshal(data, &links); err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry(nil)
	for _, registered := range registry.All() {
		site := registered.SiteID()
		t.Run(site, func(t *testing.T) {
			raw := links[site]
			if raw == "" {
				t.Fatal("缺少支持站点的分享链接样本")
			}
			matched, link, err := registry.FindSharedURL("【移动端分享】\nhttps://example.org/help、" + raw + "、打开 App 查看")
			if err != nil {
				t.Fatal(err)
			}
			if matched.SiteID() != site || link != raw {
				t.Fatalf("route = %s, %q; want %s, %q", matched.SiteID(), link, site, raw)
			}
		})
	}
}
