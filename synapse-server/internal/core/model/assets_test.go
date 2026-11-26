package model

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestWorkFileKindOfAndParseWorkFileKind(t *testing.T) {
	t.Parallel()

	kindCases := []struct {
		filename string
		want     WorkFileKind
	}{
		{"report.md", WorkFileDocument},
		{"notes.MARKDOWN", WorkFileDocument},
		{"spec.txt", WorkFileDocument},
		{"contract.PDF", WorkFileDocument},
		{"memo.doc", WorkFileDocument},
		{"memo.docx", WorkFileDocument},
		{"deck.ppt", WorkFileDocument},
		{"deck.pptx", WorkFileDocument},
		{"sheet.xls", WorkFileDocument},
		{"sheet.xlsx", WorkFileDocument},
		{"data.csv", WorkFileDocument},
		{"config.json", WorkFileDocument},
		{"index.html", WorkFileDocument},
		{"page.htm", WorkFileDocument},
		{"shot.png", WorkFileImage},
		{"photo.jpg", WorkFileImage},
		{"photo.jpeg", WorkFileImage},
		{"anim.gif", WorkFileImage},
		{"hero.webp", WorkFileImage},
		{"logo.svg", WorkFileImage},
		{"raw.bmp", WorkFileImage},
		{"demo.mp4", WorkFileVideo},
		{"clip.webm", WorkFileVideo},
		{"screen.mov", WorkFileVideo},
		{"video.m4v", WorkFileVideo},
		{"archive.zip", WorkFileOther},
		{"README", WorkFileOther},
		{"trailing.", WorkFileOther},
		{"", WorkFileOther},
	}
	for _, tc := range kindCases {
		if got := WorkFileKindOf(tc.filename); got != tc.want {
			t.Errorf("WorkFileKindOf(%q) = %q, want %q", tc.filename, got, tc.want)
		}
	}

	parseCases := []struct {
		raw  string
		want WorkFileKind
	}{
		{"document", WorkFileDocument},
		{"IMAGE", WorkFileImage},
		{" video ", WorkFileVideo},
		{"link", WorkFileLink},
		{"other", WorkFileOther},
		{"unknown", WorkFileOther},
		{"", WorkFileOther},
	}
	for _, tc := range parseCases {
		if got := ParseWorkFileKind(tc.raw); got != tc.want {
			t.Errorf("ParseWorkFileKind(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestCleanWorkFileTagsAndImmutableUpdates(t *testing.T) {
	t.Parallel()

	if got := CleanWorkFileTags(nil); got != nil {
		t.Fatalf("CleanWorkFileTags(nil) = %v, want nil", got)
	}

	longChinese := strings.Repeat("中", 25)
	got := CleanWorkFileTags([]string{
		"  #架构，设计；评审  ",
		"###",
		" , ， ; ； ",
		"GoLang",
		"golang", // case-insensitive duplicate
		longChinese,
		"Tag3",
		"Tag4",
		"Tag5",
		"Tag6-dropped",
	})
	if len(got) != MaxWorkFileTags {
		t.Fatalf("len(CleanWorkFileTags) = %d, want %d (got=%v)", len(got), MaxWorkFileTags, got)
	}
	if got[0] != "架构 设计 评审" {
		t.Fatalf("tag[0] = %q, want '架构 设计 评审'", got[0])
	}
	if got[1] != "GoLang" {
		t.Fatalf("tag[1] = %q, want 'GoLang'", got[1])
	}
	if !utf8.ValidString(got[2]) || utf8.RuneCountInString(got[2]) != MaxWorkFileTagLen {
		t.Fatalf("Chinese tag truncation corrupted UTF-8 or rune length: %q (runes=%d)", got[2], utf8.RuneCountInString(got[2]))
	}
	if !slices.Equal(got[3:], []string{"Tag3", "Tag4"}) {
		t.Fatalf("trailing tags = %v, want [Tag3 Tag4]", got[3:])
	}

	// Immutable WorkFile update helpers must not mutate receiver
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(5 * time.Minute)
	orig := WorkFile{
		ID:        "f-1",
		Name:      "draft.md",
		Kind:      WorkFileDocument,
		MimeType:  "text/markdown",
		Size:      100,
		Storage:   WorkFileStorageInternal,
		Origin:    WorkFileOriginChat,
		CreatedAt: t0,
		UpdatedAt: t0,
	}

	tagged := orig.WithTags([]string{"#报告", "报告"}, TagStateUser)
	if len(orig.Tags) != 0 || orig.TagState != "" {
		t.Fatalf("WithTags mutated original WorkFile")
	}
	if !slices.Equal(tagged.Tags, []string{"报告"}) || tagged.TagState != TagStateUser {
		t.Fatalf("WithTags result mismatch: %+v", tagged)
	}

	updated := orig.WithContent("final.pdf", WorkFileDocument, "application/pdf", 2048, t1)
	if orig.Name != "draft.md" || updated.Name != "final.pdf" || updated.Size != 2048 || !updated.UpdatedAt.Equal(t1) {
		t.Fatalf("WithContent mismatch: orig=%+v updated=%+v", orig, updated)
	}

	moved := orig.WithStorage("s3", t1)
	if orig.Storage != WorkFileStorageInternal || moved.Storage != "s3" || !moved.UpdatedAt.Equal(t1) {
		t.Fatalf("WithStorage mismatch: orig=%+v moved=%+v", orig, moved)
	}

	deleted := orig.MarkDeleted(t1)
	if orig.Deleted || !deleted.Deleted || !deleted.UpdatedAt.Equal(t1) {
		t.Fatalf("MarkDeleted mismatch: orig=%+v deleted=%+v", orig, deleted)
	}

	if ProjectStatusActive != "ACTIVE" || ProjectStatusArchived != "ARCHIVED" ||
		ProjectItemAgent != "AGENT" || ProjectItemTask != "TASK" || ProjectItemFile != "FILE" ||
		SkillDeletionPending != "PENDING" || SkillDeletionConfirmed != "CONFIRMED" || SkillDeletionCancelled != "CANCELLED" {
		t.Fatalf("unexpected asset enum constants")
	}
}
