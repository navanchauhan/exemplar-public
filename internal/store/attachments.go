package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"slices"
	"strings"
	"unicode"
)

const (
	MaxAttachments = 10        // files in one message
	MaxMessage     = 100 << 20 // all of them together
	maxGuestFiles  = 256 << 20 // everything share links may leave on one document
)

// Upload is a file someone wants to attach to a message.
type Upload struct {
	Name string
	Data []byte
	kind string
	sha  string
}

type Attachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
	SHA  string `json:"sha256"`
}

// What a message may hold, and the endings that fit each type. The first is given to a name that has none of them.
var mediaTypes = map[string][]string{
	"image/png": {".png"}, "image/jpeg": {".jpg", ".jpeg", ".jpe", ".jfif"}, "image/gif": {".gif"}, "image/webp": {".webp"}, "image/avif": {".avif"},
	"video/mp4": {".mp4", ".m4v", ".3gp"}, "video/quicktime": {".mov", ".qt"}, "video/webm": {".webm"},
	"audio/mpeg": {".mp3"}, "audio/mp4": {".m4a", ".mp4", ".m4b", ".3gp"}, "audio/aac": {".aac"}, "audio/wav": {".wav", ".wave"},
	"audio/ogg": {".ogg", ".oga", ".opus"}, "audio/flac": {".flac"}, "audio/webm": {".webm", ".weba"},
}

// checkUploads decides what each file is from its own bytes and gives it a safe name.
func checkUploads(in []Upload) ([]Upload, error) {
	if len(in) > MaxAttachments {
		return nil, fail(400, "bad_request", "A message can carry at most %d files.", MaxAttachments)
	}
	out, total := slices.Clone(in), 0
	for i := range out {
		f := &out[i]
		stem, ext := splitName(f.Name)
		shown := stem + ext
		if total += len(f.Data); len(f.Data) == 0 {
			return nil, fail(400, "bad_request", "“%s” is empty.", shown)
		}
		if len(f.Data) > MaxFile {
			return nil, fail(413, "too_large", "“%s” is larger than %d MB.", shown, MaxFile>>20)
		}
		if total > MaxMessage {
			return nil, fail(413, "too_large", "The files in one message can total %d MB.", MaxMessage>>20)
		}
		if f.kind = sniff(f.Data); f.kind == "" {
			return nil, fail(415, "unsupported_media", "“%s” can’t be attached. Pictures can be PNG, JPEG, GIF, WebP or AVIF, video can be MP4, MOV or WebM, and sound can be MP3, M4A, AAC, WAV, Ogg, FLAC or WebM.", shown)
		}
		if fits := mediaTypes[f.kind]; !slices.Contains(fits, strings.ToLower(ext)) {
			stem, ext = clip(shown, 100), fits[0]
		}
		f.Name, f.sha = stem+ext, SHA(f.Data)
	}
	return out, nil
}

// splitName keeps the last part of a path, without characters that hide or reorder what follows.
func splitName(s string) (stem, ext string) {
	s = strings.ToValidUTF8(s[strings.LastIndexAny(s, `/\`)+1:], "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	if ext = path.Ext(s); len(ext) > 12 || len(ext) < 2 {
		ext = ""
	}
	stem = strings.Trim(strings.TrimSuffix(s, ext), " .")
	if stem == "" {
		stem = "attachment"
	}
	return clip(stem, 100), ext
}

// sniff names the type of a picture, video or recording, or nothing for anything else.
func sniff(b []byte) string {
	has := func(at int, s string) bool { return len(b) >= at+len(s) && string(b[at:at+len(s)]) == s }
	head := b[:min(len(b), 1<<20)]
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"), has(0, "\xff\xd8\xff"), has(0, "GIF8"):
		if c, kind, err := image.DecodeConfig(bytes.NewReader(b)); err == nil && c.Width > 0 && c.Height > 0 {
			return "image/" + kind
		}
	case has(0, "RIFF") && has(8, "WEBP"):
		if has(12, "VP8 ") || has(12, "VP8L") || has(12, "VP8X") {
			return "image/webp"
		}
	case has(0, "RIFF") && has(8, "WAVE"):
		if bytes.Contains(head[:min(len(head), 1<<16)], []byte("fmt ")) {
			return "audio/wav"
		}
	case has(4, "ftyp"):
		return sniffBoxes(b)
	case has(0, "\x1a\x45\xdf\xa3"):
		is := func(s string) bool { return bytes.Contains(head, []byte(s)) }
		switch {
		case !bytes.Contains(b[:min(len(b), 64)], []byte("webm")):
		case is("V_VP8"), is("V_VP9"), is("V_AV1"):
			return "video/webm"
		case is("A_OPUS"), is("A_VORBIS"):
			return "audio/webm"
		}
	case has(0, "OggS"):
		first := b[:min(len(b), 256)]
		for _, codec := range []string{"OpusHead", "\x01vorbis", "\x7fFLAC", "Speex   "} {
			if bytes.Contains(first, []byte(codec)) {
				return "audio/ogg"
			}
		}
	case has(0, "fLaC"):
		return "audio/flac"
	case has(0, "ID3") && len(b) > 10:
		// The tag says how long it is, seven bits to a byte.
		n := 10 + int(b[6]&127)<<21 + int(b[7]&127)<<14 + int(b[8]&127)<<7 + int(b[9]&127)
		return sniffFrame(bytes.TrimLeft(b[min(n, len(b)):], "\x00"))
	default:
		return sniffFrame(b)
	}
	return ""
}

// sniffFrame reads the first four bytes of an MP3 or AAC frame.
func sniffFrame(b []byte) string {
	switch {
	case len(b) < 7 || b[0] != 0xff:
	case b[1]&0xf6 == 0xf0 && b[2]>>2&15 < 13:
		return "audio/aac"
	case b[1]&0xe6 == 0xe2 && b[1]>>3&3 != 1 && b[2]>>4 != 0 && b[2]>>4 != 15 && b[2]>>2&3 != 3:
		return "audio/mpeg"
	}
	return ""
}

// boxes calls fn with the name and content of each box in an MP4 family file.
func boxes(b []byte, fn func(name string, in []byte)) {
	for len(b) >= 8 {
		size, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		if size == 1 && len(b) >= 16 {
			size, head = binary.BigEndian.Uint64(b[8:]), 16
		} else if size == 0 {
			size = uint64(len(b))
		}
		if size < head || size > uint64(len(b)) {
			return
		}
		fn(string(b[4:8]), b[head:size])
		b = b[size:]
	}
}

func sniffBoxes(b []byte) string {
	var brand, also string
	var meta bool
	tracks := map[string]bool{}
	boxes(b, func(name string, in []byte) {
		switch name {
		case "ftyp":
			if len(in) >= 4 {
				brand, also = string(in[:4]), string(in[4:])
			}
		case "meta":
			meta = true
		case "moov":
			boxes(in, func(name string, in []byte) {
				if name == "trak" {
					boxes(in, func(name string, in []byte) {
						if name == "mdia" {
							boxes(in, func(name string, in []byte) {
								if name == "hdlr" && len(in) >= 12 {
									tracks[string(in[8:12])] = true
								}
							})
						}
					})
				}
			})
		}
	})
	switch {
	case brand == "avif" || brand == "avis" || brand == "mif1" && strings.Contains(also, "avif"):
		if meta {
			return "image/avif"
		}
	case tracks["soun"] && (!tracks["vide"] || strings.HasPrefix(brand, "M4A") || strings.HasPrefix(brand, "M4B")):
		return "audio/mp4"
	case tracks["vide"] && brand == "qt  ":
		return "video/quicktime"
	case tracks["vide"]:
		return "video/mp4"
	}
	return ""
}

// withFiles adds a message's files to what makes a repeat the same request. Without files nothing changes,
// so a request made before files existed still replays.
func withFiles(request any, files []Upload) any {
	if len(files) == 0 {
		return request
	}
	list := [][2]string{}
	for _, f := range files {
		list = append(list, [2]string{f.Name, f.sha})
	}
	return map[string]any{"request": request, "files": list}
}

// told is what an inbox says of a message: its words, or how many files it holds. Never a file's name.
func told(body string, files []Upload) string {
	if body != "" || len(files) == 0 {
		return body
	}
	word := map[string]string{"image": "picture", "video": "video", "audio": "recording"}
	one := word[strings.Split(files[0].kind, "/")[0]]
	for _, f := range files {
		if word[strings.Split(f.kind, "/")[0]] != one {
			one = "file"
		}
	}
	if len(files) > 1 {
		one += "s"
	}
	return fmt.Sprintf("Attached %d %s", len(files), one)
}

// attach stores the files of a message, in the same transaction as its words.
func attach(t *Tx, p *Principal, place, comment string, files []Upload) ([]Attachment, error) {
	if len(files) == 0 {
		return nil, nil
	}
	guest := strings.HasPrefix(p.ID, "link:")
	if guest {
		var held int
		if err := t.QueryRow(`SELECT coalesce(sum(a.size),0) FROM threads t JOIN comments c ON c.thread_id=t.id JOIN attachments a ON a.comment_id=c.id WHERE t.doc_id=? AND a.guest=1`, place).Scan(&held); err != nil {
			return nil, err
		}
		for _, f := range files {
			held += len(f.Data)
		}
		if held > maxGuestFiles {
			return nil, fail(413, "too_large", "Share links have used up the %d MB of files this document takes from them.", maxGuestFiles>>20)
		}
	}
	var out []Attachment
	for i, f := range files {
		a := Attachment{NewID(), f.Name, f.kind, len(f.Data), f.sha}
		if err := putBlob(t, a.SHA, f.Data); err != nil {
			return nil, err
		}
		if _, err := t.Exec(`INSERT INTO attachments(id,comment_id,pos,name,mime,size,sha,guest) VALUES(?,?,?,?,?,?,?,?)`, a.ID, comment, i, a.Name, a.Type, a.Size, a.SHA, guest); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// say adds a message to a thread.
func say(t *Tx, p *Principal, place, thread, body string, files []Upload) (Comment, error) {
	c := Comment{ID: NewID(), Author: json.RawMessage(js(p.Actor())), Body: body, Created: Now()}
	if _, err := t.Exec(`INSERT INTO comments VALUES(?,?,?,?,?,?)`, c.ID, thread, js(p.Actor()), p.Key(), body, c.Created); err != nil {
		return c, err
	}
	var err error
	c.Attachments, err = attach(t, p, place, c.ID, files)
	return c, err
}

// Attachment reads one file of a discussion for someone who may take part there.
// Without a place, its ID has to be enough, as for a thread.
func (s *Store) Attachment(p *Principal, at Place, id string) (a Attachment, data []byte, err error) {
	q, err := s.rd.Begin()
	if err != nil {
		return
	}
	defer q.Rollback()
	if at == (Place{}) {
		var thread string
		if err = noRows(q.QueryRow(`SELECT c.thread_id FROM attachments a JOIN comments c ON c.id=a.comment_id WHERE a.id=?`, id).Scan(&thread)); err != nil && !errors.Is(err, errNotFound) {
			return
		}
		at, err = placeOfThread(q, p, thread)
	} else {
		err = enter(q, p, at)
	}
	if err != nil {
		return
	}
	err = noRows(q.QueryRow(`SELECT a.id,a.name,a.mime,a.size,a.sha,b.data FROM attachments a JOIN comments c ON c.id=a.comment_id JOIN threads t ON t.id=c.thread_id JOIN blobs b ON b.sha=a.sha WHERE a.id=? AND t.doc_id=?`, id, at.key()).Scan(&a.ID, &a.Name, &a.Type, &a.Size, &a.SHA, &data))
	return
}

// attachmentsOf lists the files of every message in a place, by message.
func attachmentsOf(q querier, place string) (map[string][]Attachment, error) {
	rows, err := q.Query(`SELECT a.comment_id,a.id,a.name,a.mime,a.size,a.sha FROM threads t JOIN comments c ON c.thread_id=t.id JOIN attachments a ON a.comment_id=c.id WHERE t.doc_id=? ORDER BY a.comment_id,a.pos`, place)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Attachment{}
	for rows.Next() {
		var c string
		var a Attachment
		if err := rows.Scan(&c, &a.ID, &a.Name, &a.Type, &a.Size, &a.SHA); err != nil {
			return nil, err
		}
		out[c] = append(out[c], a)
	}
	return out, rows.Err()
}
