/* global self, URL, fetch, AbortSignal, Response */
// Only handle same-origin app document requests. Never replay mutations.
self.addEventListener('fetch', (event) => {
  const request = event.request;
  const url = new URL(request.url);
  if (
    request.method !== 'GET' ||
    request.mode !== 'navigate' ||
    url.origin !== self.location.origin ||
    /^\/(api|health|setup|migrate|db-error|auth)(\/|$)/.test(url.pathname)
  )
    return;
  event.respondWith(
    fetch(request, { signal: AbortSignal.timeout(15000) }).catch(
      () =>
        new Response(
          `<!doctype html><html lang="en"><meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>Connection interrupted</title>
    <style>body{background:#121216;color:white;font:18px system-ui;margin:15vh 8vw}button{font:inherit;padding:12px 24px}</style>
    <h1>Server unavailable</h1><p role="status">Check your Wi-Fi connection. Reconnecting automatically…</p>
    <button onclick="location.reload()">Retry</button>
    <script>
    async function check(){
      try {
        const response=await fetch('/health',{cache:'no-store',signal:AbortSignal.timeout(5000)});
        if(response.ok && (await response.json()).status==='ok'){location.reload();return}
      }catch{}
      setTimeout(check,5000);
    }
    setTimeout(check,5000);
    </script></html>`,
          { headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' } },
        ),
    ),
  );
});
