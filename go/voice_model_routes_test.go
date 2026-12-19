package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTranscriptionRoute(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	var calls atomic.Int32
	for _, id := range []string{"a", "b"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer test-"+id || r.FormValue("model") != "transcribe-"+id || r.FormValue("language") != map[string]string{"a": "zh", "b": "en"}[id] {
				t.Error("wrong speech provider or model")
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"text":"fixture-` + id + `"}`))
		}))
		defer server.Close()
		ref := "ERDAI_TEST_STT_" + strings.ToUpper(id)
		t.Setenv(ref, "test-"+id)
		if _, err := rt.configStore.db.Exec(`INSERT INTO provider_connections(id,provider,api_base,credential_ref,created_at,updated_at) VALUES (?,?,?,?,'now','now')`, id, "voice-"+id, server.URL+"/v1", ref); err != nil {
			t.Fatal(err)
		}
	}
	const role = transcriptionRoutePath + "?personaId=doubao"
	if managementRequest(t, rt, "GET", role, nil, "runtime").Code != 401 {
		t.Fatal("non-admin route read")
	}
	put := func(path, connection, lang string, rev, code int) voiceRouteView {
		t.Helper()
		r := managementRequest(t, rt, "PUT", path, voiceModelRoute{Connection: connection, Model: map[string]string{"a": "transcribe-a", "b": "transcribe-b"}[connection], Language: lang, Revision: rev}, "admin")
		if r.Code != code || strings.Contains(r.Body.String(), "ERDAI_TEST_STT") {
			t.Fatalf("route %d %s", r.Code, r.Body.String())
		}
		var out struct{ Data voiceRouteView }
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Data
	}
	send := func(version string, want int, match string) {
		t.Helper()
		r := managementRequest(t, rt, "POST", "/api/v1/voice/stt", map[string]string{"audioBase64": "QUJD", "personaId": "doubao", "routeVersion": version, "language": "ja", "model": "wrong"}, "admin")
		if r.Code != want || !strings.Contains(r.Body.String(), match) {
			t.Fatalf("got %d %s", r.Code, r.Body.String())
		}
	}
	put(transcriptionRoutePath, "a", "zh", 0, 200)
	send("", 200, "fixture-a")
	own := put(role, "b", "en", 0, 200)
	put(role, "a", "zh", 0, 409)
	send(own.Version, 200, "fixture-b")
	put(transcriptionRoutePath, "off", "", 1, 200)
	send(own.Version, 409, "未转发")
	send("", 200, "fixture-b")
	t.Setenv("ERDAI_TEST_STT_B", "")
	send("", 400, "未转发")
	put(role, "", "", 1, 200)
	send("", 400, "未转发")
	put(transcriptionRoutePath, "a", "zh", 2, 200)
	send("", 200, "fixture-a")
	partial := put(role, "", "en", 2, 200)
	if partial.Effective.Model != "transcribe-a" || partial.Effective.Connection != "a" || partial.Effective.Language != "en" {
		t.Fatal("field inheritance", partial)
	}
	t.Setenv("ERDAI_TEST_STT_B", "test-b")
	put(transcriptionRoutePath, "b", "zh", 3, 200)
	send(partial.Version, 409, "未转发")
	send("", 200, "fixture-b")
	if _, err := rt.configStore.db.Exec("UPDATE provider_connections SET protocol='google_gemini' WHERE id='b'"); err != nil {
		t.Fatal(err)
	}
	send("", 400, "未转发")
	put(role, "b", "", 3, 400)
	put(transcriptionRoutePath, "a", "zh", 4, 200)
	if v := put(role, "", "auto", 3, 200); v.Effective.Language != "" {
		t.Fatal("auto language did not override default")
	}
	if _, err := rt.configStore.db.Exec("UPDATE provider_connections SET enabled=0 WHERE id='a'"); err != nil {
		t.Fatal(err)
	}
	send("", 400, "未转发")
	if _, err := rt.configStore.db.Exec("DELETE FROM personas WHERE id='doubao'"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := rt.configStore.db.QueryRow("SELECT COUNT(*) FROM voice_model_routes WHERE scope='doubao'").Scan(&count); err != nil || count != 0 {
		t.Fatal("stale role route", err)
	}
	send("", 404, "persona")
	if calls.Load() != 5 {
		t.Fatalf("unexpected audio transfers %d", calls.Load())
	}
}

func TestSynthesisRoute(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	rt.mediaDir = t.TempDir()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var body struct{ Model, Voice, Input string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/v1/audio/speech" || r.Header.Get("Authorization") != "Bearer test-speech" || body.Input != "hello" || body.Model != "speech-model" || body.Voice != map[int32]string{1: "voice-a", 2: "voice-b", 3: "voice-a", 4: "voice-a"}[n] {
			t.Errorf("wrong synthesis destination or fields %d %v", n, body)
		}
		if n == 4 {
			http.Error(w, "provider-private", 500)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("ID3-MOCK-AUDIO-BYTES"))
	}))
	defer srv.Close()
	t.Setenv("ERDAI_TEST_SPEECH", "test-speech")
	if _, err := rt.configStore.db.Exec(`INSERT INTO provider_connections(id,provider,api_base,credential_ref,created_at,updated_at) VALUES ('speech','speech',?,'ERDAI_TEST_SPEECH','now','now')`, srv.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	const role = synthesisRoutePath + "?personaId=doubao"
	put := func(path string, r voiceModelRoute, code int) {
		t.Helper()
		res := managementRequest(t, rt, "PUT", path, r, "admin")
		if res.Code != code || strings.Contains(res.Body.String(), "test-speech") {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	play := func(want string) {
		t.Helper()
		res := managementRequest(t, rt, "POST", "/api/v1/voice/tts", map[string]any{"text": "hello", "personaId": "doubao", "voice": "wrong", "engine": "edge", "chatPlayback": true}, "admin")
		if res.Code != 200 || !strings.Contains(res.Body.String(), want) || strings.Contains(res.Body.String(), "provider-private") {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	put(transcriptionRoutePath, voiceModelRoute{Connection: "off"}, 200)
	put(synthesisRoutePath, voiceModelRoute{Connection: "speech", Model: "speech-model", Voice: "voice-a"}, 200)
	play("voice-a")
	put(role, voiceModelRoute{Connection: "speech", Model: "speech-model"}, 400)
	put(role, voiceModelRoute{Voice: "voice-b"}, 200)
	play("voice-b")
	put(role, voiceModelRoute{Connection: "off", Revision: 1}, 200)
	play(`"fallback":"text"`)
	audition := managementRequest(t, rt, "POST", "/api/v1/voice/tts", map[string]string{"text": "hello", "personaId": "doubao", "engine": "browser"}, "admin")
	if !strings.Contains(audition.Body.String(), "browser_speech") {
		t.Fatal("audition overridden by chat slot")
	}
	put(role, voiceModelRoute{Revision: 2}, 200)
	play("voice-a")
	play(`"fallback":"text"`)
	t.Setenv("ERDAI_TEST_SPEECH", "")
	play(`"fallback":"text"`)
	if calls.Load() != 4 {
		t.Fatal("unexpected transfers", calls.Load())
	}
}
