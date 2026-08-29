---
id: 002
title: "What is /api/interpreter's wire contract?"
labels: [wayfinder:research]
parent: 001
status: open
assignee:
blocked-by: []
---

## Question

Pin the exact wire contract of `/api/interpreter`, from the C++ source first
and from observed responses second, so that no later ticket has to guess it.

Answer at least:

- **Request forms.** `GET ?data=<query>`, POST with
  `application/x-www-form-urlencoded` and a `data` field, and POST with the
  query as the raw body. Which other parameters exist and are honoured
  (`bbox`, `info`, `redirect`, `debug`)? What happens when `data` is missing
  or empty?
- **Response status codes.** Which failure gives 400, which gives 429, which
  gives 504, and which errors come back **200 with an error document**. This
  is the detail most likely to be guessed wrong.
- **Content types**, one per `[out:]` format, and the encoding.
- **Error framing mid-stream.** The engine writes a payload header, then
  executes. When a hard error happens after the header is out, the C++ has
  already sent 200 and a partial document. What does the rest of the document
  look like, and what does a client see? `engine.Run` already reports a hard
  error as a remark — is that the same shape?
- **Headers** beyond content type that a client depends on.

Sources, verified to exist: `../Overpass-API/src/overpass_api/dispatch/web_query.cc`
(the CGI entry point), `.../dispatch/osm3s_query.cc`, `.../dispatch/scripting_core.cc`,
`.../frontend/cgi-helper.cc`, `.../frontend/web_output.cc` if present else
`.../frontend/output.cc`, and `.../frontend/output_handler_parser.cc` for how
the settings header picks a format. `.../dispatch/public_status.cc` is
`/api/status`, which is out of scope but shows the status conventions. The
wiki is corroboration, not authority.

Record the answer as a table a later ticket can implement from directly.
