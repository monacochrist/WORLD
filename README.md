# World Aggregator

Aggregates multiple artist websites into a unified hub. Users can browse artists, discover albums and tracks, and build playlists across any artist on the platform.

## For artists

See **[API.md](API.md)** for the data format and integration guide.

## Quick start

```bash
# 1. Add artists to config.json
# 2. Start the server
./world

# Visit http://localhost:9090
```

## API endpoints

| Route | Purpose |
|-------|---------|
| `GET /` | Aggregated artist homepage |
| `GET /api/refresh` | Clear cache and re-fetch all artist data |
| `GET /api/playlists` | List saved playlists |
| `POST /api/playlists` | Save a playlist |
| `DELETE /api/playlists` | Clear all playlists |
