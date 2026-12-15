// Spike S4-S7 browser check (throwaway).
// Serves a page on http://localhost:5173 (the origin allowed by the bucket CORS rule in
// s5_s7_s13_s15.sh) and a /presign endpoint that signs URLs against localhost.floci.io:4566.
//
//	cd scripts/spike/browser && go run .
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	endpoint = "http://localhost.floci.io:4566"
	bucket   = "spike-bucket"
)

const page = `<!doctype html>
<meta charset="utf-8">
<title>okuru spike S4-S7</title>
<style>body{font:14px monospace;max-width:900px;margin:2em auto}pre{background:#eee;padding:.5em;white-space:pre-wrap}</style>
<h1>Floci spike: S4-S7</h1>
<p>Origin: <code id="o"></code></p>
<input type="file" id="f"> <button id="run">Run all checks</button>
<pre id="log"></pre>
<script>
document.getElementById('o').textContent = location.origin;
const log = (m) => { document.getElementById('log').textContent += m + '\n'; };
async function presign(kind, key, size, name) {
  const q = new URLSearchParams({kind, key, size, name});
  return (await fetch('/presign?' + q)).json();
}
document.getElementById('run').onclick = async () => {
  const file = document.getElementById('f').files[0];
  if (!file) { log('choose a file first (use a file with a Japanese name for S5)'); return; }
  const key = 'files/browser-' + Date.now();

  // S4 / S6 / S7: PUT with signed Content-Length
  const p = await presign('put', key, file.size, file.name);
  try {
    const r = await fetch(p.url, {method: 'PUT', body: file});
    log('S4 PUT (correct size): HTTP ' + r.status + ', ETag readable by JS (S7): ' + r.headers.get('ETag'));
  } catch (e) { log('S4/S7 PUT (correct size) FAILED: ' + e + ' (CORS or unreachable host?)'); }

  // S4: size mismatch must be rejected
  const p2 = await presign('put', key + '-bad', file.size, file.name);
  try {
    const r = await fetch(p2.url, {method: 'PUT', body: new Blob([file, 'EXTRA'])});
    log('S4 PUT (size mismatch): HTTP ' + r.status + (r.status >= 400 ? '  -> rejected (PASS)' : '  -> ACCEPTED (FAIL: fall back to HeadObject check in complete)'));
  } catch (e) { log('S4 PUT (size mismatch) network/CORS error: ' + e + ' (counts as rejected if S4 correct-size PUT worked)'); }

  // S5: GET with Content-Disposition (open in a new tab -> should download with the Japanese name)
  const g = await presign('get', key, file.size, file.name);
  log('S5 GET URL: ' + g.url);
  const a = document.createElement('a');
  a.href = g.url; a.textContent = 'S5: click -> must download as "' + file.name + '"';
  document.getElementById('log').appendChild(a);
  document.getElementById('log').appendChild(document.createTextNode('\n'));
};
</script>`

func main() {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	if err != nil {
		log.Fatal(err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	ps := s3.NewPresignClient(client)

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	http.HandleFunc("/presign", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		key, name := q.Get("key"), q.Get("name")
		size, _ := strconv.ParseInt(q.Get("size"), 10, 64)
		var url string
		var err error
		if q.Get("kind") == "put" {
			out, e := ps.PresignPutObject(ctx, &s3.PutObjectInput{
				Bucket: aws.String(bucket), Key: aws.String(key), ContentLength: aws.Int64(size),
			}, s3.WithPresignExpires(5*time.Minute))
			err = e
			if e == nil {
				url = out.URL
			}
		} else {
			out, e := ps.PresignGetObject(ctx, &s3.GetObjectInput{
				Bucket: aws.String(bucket), Key: aws.String(key),
				ResponseContentDisposition: aws.String(contentDisposition(name)),
			}, s3.WithPresignExpires(5*time.Minute))
			err = e
			if e == nil {
				url = out.URL
			}
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"url": url})
	})
	log.Println("open http://localhost:5173")
	log.Fatal(http.ListenAndServe("localhost:5173", nil))
}

func contentDisposition(name string) string {
	return "attachment; filename*=UTF-8''" + pctEncode(name)
}

func pctEncode(s string) string {
	const hex = "0123456789ABCDEF"
	var b []byte
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b = append(b, c)
		} else {
			b = append(b, '%', hex[c>>4], hex[c&15])
		}
	}
	return string(b)
}
