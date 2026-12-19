package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppearanceLibraryCRUDAndMissingIdentityReferenceClassification(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	mediaDir := t.TempDir()
	rt.configStore.mediaDir = mediaDir

	name := "测试专属外观库"
	desc := "日常真实写真外观"
	visual := "成年女性，齐肩黑发，淡妆，日常居家舒适风格"
	outfitLength := "short"
	lib, err := rt.configStore.createAppearanceLibrary("default", appearanceLibraryPayload{
		Name:              &name,
		Description:       &desc,
		VisualDescription: &visual,
		OutfitLength:      &outfitLength,
	})
	if err != nil {
		t.Fatalf("createAppearanceLibrary failed: %v", err)
	}
	if lib.Name != name || lib.OutfitLength != "short" {
		t.Fatalf("unexpected created library: %+v", lib)
	}

	// Missing identity reference classifies specifically as appearance_missing rather than unknown.
	missingErr := errors.New("selected appearance library has no usable identity reference; generation was not submitted")
	if got := classifyProviderFailure(missingErr); got != failureClassAppearanceMissing {
		t.Fatalf("classifyProviderFailure(missing identity ref) = %q, want %q", got, failureClassAppearanceMissing)
	}
	disabledErr := errors.New("image generation is disabled")
	if got := classifyProviderFailure(disabledErr); got != failureClassNotConfigured {
		t.Fatalf("classifyProviderFailure(disabled) = %q, want %q", got, failureClassNotConfigured)
	}

	// Verify readReferenceDataURI confines files cleanly inside mediaDir and rejects path escapes.
	refFile := filepath.Join(mediaDir, "identity-sample.jpg")
	if err := os.WriteFile(refFile, []byte("fake-jpeg-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataURI, err := rt.configStore.readReferenceDataURI("identity-sample.jpg", "image/jpeg")
	if err != nil || !strings.HasPrefix(dataURI, "data:image/jpeg;base64,") {
		t.Fatalf("readReferenceDataURI failed: uri=%q err=%v", dataURI, err)
	}
	if uri, err := rt.configStore.readReferenceDataURI("../escape.jpg", "image/jpeg"); err == nil && uri != "" {
		t.Fatalf("expected path traversal reference filename to return empty or error, got %q", uri)
	}
	if _, err := rt.configStore.readReferenceDataURI("missing-sample.jpg", "image/jpeg"); err == nil {
		t.Fatal("expected missing reference file to return error")
	}

	// Deleting a library with no bindings succeeds and removes it from lookup.
	deleted, err := rt.configStore.deleteAppearanceLibrary("default", lib.ID)
	if err != nil || !deleted {
		t.Fatalf("deleteAppearanceLibrary failed: deleted=%v err=%v", deleted, err)
	}
	if _, found, err := rt.configStore.appearanceLibrary("default", lib.ID); err != nil || found {
		t.Fatalf("expected deleted library gone, found=%v err=%v", found, err)
	}
}
