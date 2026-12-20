package main

import (
	"encoding/binary"
	"io"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	avatar3DFormatBuiltin    = "builtin-3d"
	glbBinaryMagic           = uint32(0x46546C67) // "glTF" little-endian
	glbBinaryVersion         = uint32(2)
	glbMinHeaderBytes        = 12
	defaultMaxAvatar3DBytes  = int64(64 << 20)
	avatar3DMultipartPadding = int64(2 << 20)
)

// maxAvatar3DModelBytesOverride allows unit tests to exercise the size cap without allocating 65 MiB.
var maxAvatar3DModelBytesOverride atomic.Int64

// validateGLBHeader validates that data starts with a glTF 2.0 binary container header
// (12-byte minimum, little-endian magic "glTF" 0x46546C67, version == 2).
// Both .glb and .vrm models share the glTF 2.0 binary container format.
func validateGLBHeader(data []byte) error {
	if len(data) < glbMinHeaderBytes {
		return coreInvalid("3D model header is too short (expected >= 12 bytes)")
	}
	magic := binary.LittleEndian.Uint32(data[0:4])
	if magic != glbBinaryMagic {
		return coreInvalid("invalid 3D model magic header (expected glTF binary)")
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version != glbBinaryVersion {
		return coreInvalid("unsupported glTF binary version (expected version 2)")
	}
	return nil
}

func inspectAvatar3DInfo(personaID, personaDir, manifestRel string) *avatar3DInfo {
	candidates := make([]string, 0, 3)
	if cleaned, ok := sanitizeAvatarRelPath(manifestRel); ok && strings.HasPrefix(cleaned, "3d/") {
		ext := strings.ToLower(pathpkg.Ext(cleaned))
		if _, allowed := valid3DModelExts[ext]; allowed {
			candidates = append(candidates, cleaned)
		}
	}
	for _, fallback := range []string{"3d/model.vrm", "3d/model.glb"} {
		dup := false
		for _, existing := range candidates {
			if existing == fallback {
				dup = true
				break
			}
		}
		if !dup {
			candidates = append(candidates, fallback)
		}
	}
	for _, rel := range candidates {
		fullPath := filepath.Join(personaDir, filepath.FromSlash(rel))
		info, err := os.Stat(fullPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			continue
		}
		ext := strings.ToLower(pathpkg.Ext(rel))
		return &avatar3DInfo{
			ModelURL: encodeAvatarFileURL(pathpkg.Join(personaID, rel), info.ModTime().Unix()),
			Format:   strings.TrimPrefix(ext, "."),
			FileName: pathpkg.Base(rel),
			FileSize: info.Size(),
		}
	}
	return &avatar3DInfo{Format: avatar3DFormatBuiltin}
}

// handleCompanionAvatar3DUpload handles POST /api/v1/companion/avatar-pack/3d.
// Accepts multipart form fields: personaId and file (.glb or .vrm, <= 64 MiB).
func (a *AgentRuntime) handleCompanionAvatar3DUpload(w http.ResponseWriter, r *http.Request) error {
	limit := maxAvatar3DModelBytesOverride.Load()
	if limit <= 0 {
		limit = defaultMaxAvatar3DBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+avatar3DMultipartPadding)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		return coreInvalid("failed to parse multipart 3D model upload: " + err.Error())
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	pid, ok := sanitizeAvatarPersonaID(r.FormValue("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return coreInvalid("file is required")
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(header.Filename)))
	if _, allowed := valid3DModelExts[ext]; !allowed {
		return coreInvalid("unsupported 3D model extension (only .glb and .vrm are allowed): " + ext)
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return coreInvalid("failed to read 3D model upload: " + err.Error())
	}
	if int64(len(data)) > limit {
		return coreInvalid("3D model exceeds maximum allowed size (64 MiB)")
	}
	if err := validateGLBHeader(data); err != nil {
		return err
	}

	relPath := "3d/model" + ext
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	modelDir := filepath.Join(personaDir, "3d")
	destPath := filepath.Join(modelDir, "model"+ext)
	if err := writeAvatarFileAtomic(destPath, data, 0o600); err != nil {
		return err
	}
	// Remove stale alternate extension (e.g. model.glb when switching to model.vrm).
	for otherExt := range valid3DModelExts {
		if otherExt != ext {
			_ = os.Remove(filepath.Join(modelDir, "model"+otherExt))
		}
	}

	manifest := loadAvatarManifest(personaDir)
	manifest.Mode = avatarMode3D
	manifest.Model3D = relPath
	if err := saveAvatarManifest(personaDir, manifest); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}

// handleCompanionAvatar3DDelete handles DELETE /api/v1/companion/avatar-pack/3d?personaId=...
func (a *AgentRuntime) handleCompanionAvatar3DDelete(w http.ResponseWriter, r *http.Request) error {
	pid, ok := sanitizeAvatarPersonaID(r.URL.Query().Get("personaId"))
	if !ok {
		return coreInvalid("invalid personaId")
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()

	personaDir := filepath.Join(a.resolveAvatarRootDir(), pid)
	_ = os.RemoveAll(filepath.Join(personaDir, "3d"))

	manifest := loadAvatarManifest(personaDir)
	if manifest.Model3D != "" {
		manifest.Model3D = ""
		if err := saveAvatarManifest(personaDir, manifest); err != nil {
			return err
		}
	}
	mgmtWriteData(w, http.StatusOK, a.buildAvatarPackResponse(pid))
	return nil
}
