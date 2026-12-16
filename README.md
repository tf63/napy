# napy

A CLI that copies an image file to the clipboard.

## Requirements

- macOS (uses `osascript`)
- Go 1.27 or later

## Installation

```sh
go install github.com/tf63/napy@latest
```

## Usage

```sh
napy <image>
```

## Supported formats

- PNG
- JPEG
- GIF

The format is detected from the file content, not from the extension.
