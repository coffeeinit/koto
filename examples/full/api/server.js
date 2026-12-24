// Minimal shop API for the full example. No dependencies.
const http = require("http");
const port = process.env.PORT || 8080;
http.createServer((req, res) => {
  if (req.url === "/health" || req.url === "/ready") {
    res.writeHead(200, {"content-type": "application/json"});
    return res.end(JSON.stringify({ok: true}));
  }
  res.writeHead(200, {"content-type": "application/json"});
  res.end(JSON.stringify({service: "shop-api", path: req.url}));
}).listen(port, () => console.log("shop-api listening on " + port));
