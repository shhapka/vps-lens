package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

type speedMirror struct {
	name   string
	target url.URL
}

var regionalMirrors = []speedMirror{
	{"Фалькенштайн, DE", url.URL{Scheme: "https", Host: "fsn1-speed.hetzner.com", Path: "/100MB.bin"}},
	{"Ашберн, US", url.URL{Scheme: "https", Host: "ash-speed.hetzner.com", Path: "/100MB.bin"}},
	{"Сингапур, SG", url.URL{Scheme: "https", Host: "sin-speed.hetzner.com", Path: "/100MB.bin"}},
}

var uploadEndpoint = url.URL{Scheme: "https", Host: "speed.cloudflare.com", Path: "/__up"}

type networkDetails struct {
	Locations []networkLocation `json:"locations"`
	Upload    uploadResult      `json:"upload"`
}

type networkLocation struct {
	Name string `json:"name"`
	downloadResult
}

type uploadResult struct {
	Target   string  `json:"target"`
	Transfer *sample `json:"transfer,omitempty"`
	Error    string  `json:"error,omitempty"`
}

func checkFullNetwork(ctx context.Context, target *url.URL, mirrors []speedMirror, uploadTarget *url.URL, update progressUpdate) networkResult {
	update.phase("Загрузка · " + target.Hostname())
	result := checkNetwork(ctx, target)
	update.phase("Отдача · " + uploadTarget.Hostname())
	details := &networkDetails{
		Locations: make([]networkLocation, 0, len(mirrors)),
		Upload:    measureUpload(ctx, uploadTarget),
	}
	result.Details = details
	incomplete := details.Upload.Error != ""
	// Avoid benchmark downloads competing with one another for the same link.
	for _, mirror := range mirrors {
		update.phase("Загрузка · " + mirror.name)
		measurement := measureDownload(ctx, &mirror.target, true)
		details.Locations = append(details.Locations, networkLocation{mirror.name, measurement})
		incomplete = incomplete || measurement.Error != ""
	}
	if incomplete && result.Error == "" {
		result.Error = "часть расширенных сетевых замеров не завершилась"
	}
	return result
}

type uploadBody struct {
	reader *bytes.Reader
	read   atomic.Int64
}

func (body *uploadBody) Read(buffer []byte) (int, error) {
	n, err := body.reader.Read(buffer)
	body.read.Add(int64(n))
	return n, err
}

func measureUpload(ctx context.Context, target *url.URL) uploadResult {
	result := uploadResult{Target: targetLabel(target)}
	if err := ctx.Err(); err != nil {
		result.Error = errorMessage(err)
		return result
	}
	payload := make([]byte, networkTestBytes)
	if _, err := rand.Read(payload); err != nil {
		result.Error = errorMessage(err)
		return result
	}
	body := &uploadBody{reader: bytes.NewReader(payload)}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), body)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	request.ContentLength = int64(len(payload))
	request.Header.Set("Content-Type", "application/octet-stream")
	started := time.Now()
	response, err := performRequest(request, networkTimeout)
	if err != nil {
		result.Error = errorMessage(err)
		return result
	}
	elapsed := time.Since(started)
	defer response.Body.Close()
	if err := checkResponse(response, false); err != nil {
		result.Error = errorMessage(err)
		return result
	}
	sent := body.read.Load()
	if sent != request.ContentLength {
		result.Error = fmt.Sprintf("сервер ответил до завершения отправки (%d из %d байт)", sent, request.ContentLength)
		return result
	}
	transfer := newSample(sent, elapsed)
	result.Transfer = &transfer
	return result
}
