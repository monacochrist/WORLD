# Artist Integration Guide

To appear in the World Aggregator, your artist website must expose an `initialCfg` JSON object in its HTML. The aggregator scrapes this from your homepage at `/`.

## Required: `initialCfg` JSON

Embed this in your site's HTML (typically in a `<script>` tag):

```html
<script>
const initialCfg = {
  "title": "Your Artist Name",
  "bg_color": "#000000",
  "title_color": "#ffffff",
  "monthly_users": 0,        // optional, aggregator uses API instead
  "buttons": [],              // optional, not currently shown
  "audio_tracks": [],         // optional standalone tracks
  "albums": []                // optional albums
};
</script>
```

### Album format

```json
{
  "name": "Album Title",
  "image_url": "cover.jpg",           // filename in your /images/ dir or full URL
  "tracks": [
    {
      "name": "Artist - Song Title",
      "url": "song.mp3",              // filename in your /audio/ dir or full URL
      "streams": 3847                  // optional stream count for display
    }
  ],
  "x": 50,   // position (used on your site, ignored by aggregator)
  "y": 50
}
```

### Standalone audio track format

```json
{
  "name": "Artist - Song Title",
  "url": "song.mp3",
  "loop": false,
  "x": 50,
  "y": 50
}
```

## Required: Active Users API

The aggregator calls `GET /api/public/active-users` on your domain to get listener counts. Return JSON:

```json
{"active_users": 142}
```

This endpoint should count unique users with `seconds_listened > 0`.

## Required: Audio & Image Serving

Your site must serve audio and image files at standard paths:

| Path | Purpose |
|------|---------|
| `/audio/filename.mp3` | Audio files (with Range support for seeking) |
| `/images/filename.jpg` | Album cover images |

Both should respect the `Referer` header to prevent hotlinking.

## File hosting

Place your files alongside your server binary:

```
your-site/
├── audio_files/
│   ├── song10.mp3
│   └── song11.mp3
├── images/
│   └── cover.jpg
└── main.go (your server)
```

## Quick checklist

- [ ] Embed `initialCfg` in your homepage HTML
- [ ] Serve audio files at `/audio/*` with Range support
- [ ] Serve images at `/images/*`
- [ ] Implement `GET /api/public/active-users` returning `{"active_users": N}`
- [ ] Make sure your server is publicly accessible

## Example: minimal artist setup

```html
<script>
const initialCfg = {
  "title": "My Band",
  "albums": [{
    "name": "Debut EP",
    "image_url": "ep-cover.jpg",
    "tracks": [
      {"name": "My Band - Track One", "url": "track1.mp3", "streams": 1200},
      {"name": "My Band - Track Two", "url": "track2.mp3", "streams": 800}
    ]
  }]
};
</script>
```

That's all the aggregator needs. Your site can have any design, colors, layout, and extra features — only these data fields are read.
