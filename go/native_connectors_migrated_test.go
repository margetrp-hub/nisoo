package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestWebchatHTTPInboundEncryptedCursorOutbound(t *testing.T) {
	runtime := newIdleRuntime(t)
	defer runtime.Close()
	t.Setenv("ERDAI_WEBCHAT_TEST_TOKEN", "webchat-secret")
	connector, err := newWebchatConnector(runtime, mgmtPlatform{
		ID: "webchat-primary", Type: webchatTransport,
		Settings:       map[string]any{"webchat_host": "127.0.0.1", "webchat_port": float64(6200), "webchat_api_path": "/api/v1/webchat", "admin_ids": "admin-user"},
		CredentialRefs: map[string]any{"webchat_token": "ERDAI_WEBCHAT_TEST_TOKEN"},
	})
	if err != nil {
		t.Fatal(err)
	}
	connector.port = 0
	if err = connector.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer connector.Close()
	endpoint := "http://" + connector.server.Address() + connector.path + "/conversations/conversation-one/messages"
	unauthorized, _ := http.Post(endpoint, "application/json", strings.NewReader(`{}`))
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.StatusCode)
	}
	payload := `{"messageId":"web-message-1","senderId":"admin-user","senderName":"管理","text":"帮我看看","attachments":[{"kind":"image","sourceUrl":"https://img.example/in.png","name":"in.png"}]}`
	request, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer webchat-secret")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("inbound status = %d", response.StatusCode)
	}
	eventID := runtime.platformPseudonym("event", "webchat-primary:web-message-1")
	waitForPlatformRun(t, runtime, eventID)
	var replyHandle string
	var isAdmin bool
	if err = runtime.db.QueryRow(`SELECT reply_handle, is_admin FROM agent_runs WHERE event_id = ?`, eventID).Scan(&replyHandle, &isAdmin); err != nil {
		t.Fatal(err)
	}
	route, err := runtime.platformRoute(context.Background(), replyHandle)
	if err != nil || !isAdmin || route.TargetID != "conversation-one" {
		t.Fatalf("route = %+v admin=%v: %v", route, isAdmin, err)
	}
	if err = connector.Deliver(context.Background(), route, leasedTransportDelivery{ID: "web-delivery-1", Message: transportDeliveryMessage{Text: "看好了"}}); err != nil {
		t.Fatal(err)
	}
	eventsRequest, _ := http.NewRequest(http.MethodGet, "http://"+connector.server.Address()+connector.path+"/conversations/conversation-one/events?after=0", nil)
	eventsRequest.Header.Set("Authorization", "Bearer webchat-secret")
	eventsResponse, err := http.DefaultClient.Do(eventsRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer eventsResponse.Body.Close()
	var events struct {
		Items []webchatStoredMessage `json:"items"`
	}
	if err = json.NewDecoder(eventsResponse.Body).Decode(&events); err != nil || len(events.Items) != 1 || events.Items[0].Text != "看好了" || events.Items[0].Sequence < 1 {
		t.Fatalf("events = %+v: %v", events, err)
	}
	var stored []byte
	if err = runtime.db.QueryRow(`SELECT message_cipher FROM webchat_outbound_messages WHERE delivery_id = ?`, "web-delivery-1").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "看好了") {
		t.Fatal("WebChat outbound message was stored as plaintext")
	}
}
