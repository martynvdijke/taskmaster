# Recap Sharing Metadata — Phase 1 Design

## Status

Approved for specification on 2026-11-28. This document covers only the first sharing phase: useful link previews for the existing public episode recap URL.

## Problem

The public episode recap already exists at `/?recap=<id>` and includes working **Copy link** and **Print / save PDF** controls. However, its episode-specific title is assigned by JavaScript after the page loads. Social crawlers and messaging apps generally do not execute that JavaScript, so shared recap links unfurl with the generic scoreboard title and description or no useful preview.

## Goal

Make the existing recap URL produce an accurate, episode-specific preview when pasted into a messaging app or social site, without changing the recap UI or adding a new sharing subsystem.

## Non-goals

- No new recap route such as `/recap/{id}`.
- No generated recap images, canvas rendering, or image dependencies.
- No new share button; the existing **Copy link** control remains unchanged.
- No native mobile Web Share API integration.
- No broader player-profile or leaderboard sharing.
- No database schema, migration, configuration, or dependency changes.

## User experience

A viewer opens an episode recap, uses the existing **Copy link** button, and pastes `/?recap=<id>` into a supported app. The app displays the episode number and name, a short recap description, and a link back to the canonical recap URL. Opening the link continues to render the existing read-only recap exactly as it does today.

## Architecture

Extend the existing server-side HTML rewrite in `internal/api/server.go`:

- `handleIndex` passes the request context into page serving.
- `servePage` keeps its current behavior for `admin.html` and ordinary scoreboard requests.
- For an index request with a valid recap query, the server looks up the episode through the existing store and builds a small HTML metadata fragment.
- The fragment replaces the generic `<title>` and description meta tag in `web/index.html`, then adds Open Graph, Twitter, and canonical tags before `</head>`.
- The existing Umami injection remains intact and composes with the metadata fragment.
- `web/assets/app.js` remains unchanged. Its runtime title and recap rendering continue to work as before.

This uses the current embedded-static-page architecture and adds no route or client-side dependency.

## Data flow

1. A request arrives for `/?recap=<id>`.
2. The server parses the recap ID and confirms the request is not in live mode, matching the client’s mode precedence.
3. The server lists episodes and finds the requested public episode.
4. If found, it builds metadata from the episode’s number, optional name, and public recap URL.
5. The server escapes every dynamic value with `html.EscapeString` and rewrites the page head.
6. The browser receives the same recap application with accurate crawler-visible metadata.
7. The existing client fetches `/api/state` and renders the recap as it does today.

## Metadata contract

For a valid recap, the response contains:

- `<title>Episode {number} recap — Taskmaster Points</title>`
- A description containing the episode number, optional episode name, and a summary of the recap contents.
- `og:type=website`
- `og:title`
- `og:description`
- `og:url`
- `twitter:card=summary`
- A canonical link.

The canonical and `og:url` values are absolute HTTP(S) URLs derived from the request origin. The scheme uses `X-Forwarded-Proto` only when its value is exactly `http` or `https`; otherwise it uses TLS detection. The URL contains the normalized `/` path and `recap=<id>` query, excluding unrelated query parameters.

No `og:image` or `twitter:image` is emitted in this phase.

## Error handling and fallbacks

The current generic scoreboard metadata remains unchanged when:

- The request is for `/admin`.
- The request is in live mode.
- The recap query is missing, malformed, zero, or negative.
- The episode does not exist.
- The store is unavailable or the lookup fails.
- The request host cannot form a valid HTTP(S) origin.

Metadata failure must never prevent the recap page from loading. Dynamic values are HTML-escaped, and the server does not expose any non-public episode data.

## Testing

Add focused API tests that verify:

- A valid recap returns episode-specific title, description, Open Graph tags, Twitter card, and canonical URL.
- The absolute URL uses the test server origin.
- `X-Forwarded-Proto: https` produces HTTPS canonical URLs.
- Episode names containing HTML-sensitive characters are escaped.
- Invalid, zero, negative, and unknown recap IDs retain generic metadata.
- A recap query combined with `view=live` retains generic live-page metadata.
- `/admin` is unaffected.
- Missing or failing store access falls back to generic metadata without failing the page response.

Keep the existing episode-recap end-to-end test passing to confirm the rendered recap, read-only chrome, task matrix, standings, and standout calculations are unchanged.

## Rollout and later phases

Phase 1 ships independently and requires no data migration or operational configuration.

Possible later phases, each requiring its own design:

1. Add a reusable static preview image for all shared links.
2. Upgrade the existing recap action to native mobile sharing where supported.
3. Introduce clean `/recap/{id}` URLs with backward compatibility.
4. Generate episode-specific social card images.
