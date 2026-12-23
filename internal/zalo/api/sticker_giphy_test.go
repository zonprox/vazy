package api

import "testing"

func TestParseStickerListPreservesSpriteAndDuration(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"list":[{"id":41957,"cateId":102,"type":1,"text":"hi","stickerUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130","stickerSpriteUrl":"https://zalo-api.zadn.vn/api/emoticon/sprite?eid=41957&size=130","stickerWebpUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130","totalFrames":4,"duration":600}]}`)
	items := parseStickerList(raw)
	if len(items) != 1 {
		t.Fatalf("expected 1 sticker, got %d", len(items))
	}
	it := items[0]
	if it.ID != 41957 || it.CateID != 102 || it.TotalFrames != 4 || it.Duration != 600 {
		t.Fatalf("unexpected sticker metadata: %+v", it)
	}
	wantSprite := "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=41957&size=130"
	if it.SpriteURL != wantSprite {
		t.Fatalf("SpriteURL = %q, want %q", it.SpriteURL, wantSprite)
	}
	if got := StickerSpriteURL(41957); got != wantSprite {
		t.Fatalf("StickerSpriteURL(41957) = %q, want %q", got, wantSprite)
	}
}
