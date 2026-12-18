package ownerweb

import (
	"io"
	"net/http"
	"strings"
)

// SetOwnerDownloads is called before the portal listener starts.
func SetOwnerDownloads(h http.Handler) {
	connWeb.downloads = http.StripPrefix("/connections", h)
}

func (p *connPortal) download(w http.ResponseWriter, r *http.Request) {
	if p.downloads == nil || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		(r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	if p.authed(r) {
		p.downloads.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet || r.Header.Get("Range") != "" {
		http.NotFound(w, r)
		return
	}
	// Do not look up a publication or disclose its metadata before Face ID.
	nonce := RandomHex(16)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, _ = io.WriteString(w, strings.Replace(downloadHTML, "<script>", `<script nonce="`+nonce+`">`, 1))
}

const downloadHTML = `<!doctype html><html lang="ru"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Скачать файл · MCPshka</title>
<h1>Файл с H96</h1><button id="login">Скачать с Face ID</button>
<p id="status" role="status"></p><a hidden id="retry" href="">Скачать ещё раз</a>
<script>
` + connectionLoginJS + `
async function load(){
  $('login').hidden=true;
  $('retry').hidden=false;
  status.textContent='Если загрузка не началась, нажмите «Скачать ещё раз».';
  location.reload();
}
</script></html>`
