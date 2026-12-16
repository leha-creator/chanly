package vkord

import (
	"context"
	"net/http"
	"testing"

	"github.com/leha-creator/chanly/internal/platform/outbound"
)

type sendFunc func(context.Context, outbound.Call) (outbound.Response, error)

func (f sendFunc) Do(ctx context.Context, call outbound.Call) (outbound.Response, error) {
	return f(ctx, call)
}

func TestCreativeAndERIRStatus(t *testing.T) {
	const id = "chanly-test"
	const erid = "test-marker"
	var calls []outbound.Call
	client, err := newClient(sendFunc(func(_ context.Context, call outbound.Call) (outbound.Response, error) {
		calls = append(calls, call)
		if call.Operation == "VKORD.creative/erir_status" {
			return outbound.Response{Body: []byte(`{"erir_status":"processing","messages":null}`)}, nil
		}
		return outbound.Response{Body: []byte(`{"erid":"test-marker"}`)}, nil
	}), Sandbox, "test-token")
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	created, err := client.UpsertCreative(ctx, id, Creative{Form: "text_block", KKTUs: []string{"30.15.1"}})
	if err != nil || created.ERID != erid {
		t.Fatalf("create = %+v, %v", created, err)
	}
	read, err := client.GetCreative(ctx, id)
	if err != nil || read.ERID != created.ERID {
		t.Fatalf("read = %+v, %v", read, err)
	}
	status, err := client.GetStatus(ctx, "creative", id)
	if err != nil || status.Value != "processing" {
		t.Fatalf("status = %+v, %v", status, err)
	}

	if calls[0].Method != http.MethodPut || !calls[0].NoRetry || calls[0].URL != SandboxURL+"/v3/creative/"+id {
		t.Fatal("creative must use the VK v3 PUT without inline replay")
	}
	if calls[1].Method != http.MethodGet || calls[1].URL != calls[0].URL {
		t.Fatal("creative read must look up the same external ID")
	}
	if calls[2].Method != http.MethodGet || calls[2].URL != SandboxURL+"/v1/creative/"+id+"/erir_status" {
		t.Fatal("ERIR status must be read by object type and external ID")
	}
	for _, call := range calls {
		if !call.Sensitive || call.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("VK requests must be sensitive and authenticated")
		}
	}
}
