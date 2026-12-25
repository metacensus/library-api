package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// pdfMagic opens every PDF (ISO 32000-2, 7.5.2).
var pdfMagic = []byte("%PDF-")

func (h *Handlers) ListPublicationVersions(ctx context.Context, req *v1.PublicationVersionListRequest) (*v1.PublicationVersionList, error) {
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	versions, err := u.ListPublicationVersions(ctx, req.GetPublicationId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.PublicationVersionList{Items: versions}, nil
}

// CreatePublicationVersion finds or creates a version of the publication: the
// version holding a posted identifier, else the one at the same stage and
// published, else a new one. An identifier the publication itself holds names
// the publication and not a version alone, so the version does not take it.
func (h *Handlers) CreatePublicationVersion(ctx context.Context, req *v1.PublicationVersionCreateRequest) (*v1.PublicationVersion, error) {
	if _, cerr := h.caller(ctx); cerr != nil {
		return nil, cerr
	}
	if req.GetStage() == v1.PublicationVersion_Unspecified {
		return nil, badRequest(routes.CodeStageMissing, "a version names its stage")
	}
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	pub, err := u.GetPublication(ctx, req.GetPublicationId())
	if err != nil {
		return nil, mapErr(err)
	}
	var ids []*v1.Identifier
	for _, posted := range req.GetIdentifiers() {
		id, berr := normalizeIdentifier(posted)
		if berr != nil {
			return nil, berr
		}
		if !holds(pub, id) && !slices.ContainsFunc(ids, func(have *v1.Identifier) bool { return proto.Equal(have, id) }) {
			ids = append(ids, id)
		}
	}
	find := func() (*v1.PublicationVersion, error) {
		versions, err := u.ListPublicationVersions(ctx, pub.GetId())
		if err != nil {
			return nil, mapErr(err)
		}
		for _, v := range versions {
			if slices.ContainsFunc(v.GetIdentifiers(), func(have *v1.Identifier) bool {
				return slices.ContainsFunc(ids, func(id *v1.Identifier) bool { return proto.Equal(have, id) })
			}) {
				return v, nil
			}
		}
		for _, v := range versions {
			if v.GetStage() == req.GetStage() && v.GetPublished() == req.GetPublished() {
				return v, nil
			}
		}
		return nil, nil
	}
	if v, err := find(); v != nil || err != nil {
		return v, err
	}
	record := &v1.PublicationVersion{
		Id:            store.NewID(store.PublicationVersionID),
		Recorded:      timestamppb.New(h.now()),
		PublicationId: pub.GetId(),
		Stage:         req.GetStage(),
		Identifiers:   ids,
		Published:     req.GetPublished(),
	}
	if err := u.CreatePublicationVersion(ctx, record); err != nil {
		if store.KindOf(err) == store.AlreadyExists {
			// Another request added it first.
			if v, ferr := find(); v != nil || ferr != nil {
				return v, ferr
			}
		}
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListPublicationFiles(ctx context.Context, req *v1.PublicationFileListRequest) (*v1.PublicationFileList, error) {
	fs, ferr := h.fileStore()
	if ferr != nil {
		return nil, ferr
	}
	files, err := fs.ListPublicationFiles(ctx, req.GetPublicationId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.PublicationFileList{Items: files}, nil
}

// CreatePublicationFile holds the posted bytes, then records the file naming
// them and seals the record with the institution key, so a record never names
// bytes that are not held. The digest is the server's own, of the bytes it
// holds, and the record's author the caller. A version already holding those
// bytes answers with its existing file, which keeps the name and the member
// of the first upload. A refused seal or record write leaves bytes no file
// names. The handler never deletes them, since another upload of the same
// bytes may have named them since; store.Bytes says who reclaims them.
func (h *Handlers) CreatePublicationFile(ctx context.Context, req *v1.PublicationFileCreateRequest) (*v1.PublicationFile, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if h.institution == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "the service holds no institution key to seal the file with"}
	}
	fs, ferr := h.fileStore()
	if ferr != nil {
		return nil, ferr
	}
	b, berr := h.bytesStore()
	if berr != nil {
		return nil, berr
	}
	u, uerr := h.unsignedStore()
	if uerr != nil {
		return nil, uerr
	}
	if !bytes.HasPrefix(req.GetBytes(), pdfMagic) {
		return nil, badRequest(routes.CodeNotPDF, "the bytes are not a PDF")
	}
	version, err := u.GetPublicationVersion(ctx, req.GetPublicationVersionId())
	if err != nil {
		return nil, mapErr(err)
	}
	sum := sha256.Sum256(req.GetBytes())
	digest := hex.EncodeToString(sum[:])
	if err := b.PutBytes(ctx, digest, req.GetBytes()); err != nil {
		return nil, mapErr(err)
	}
	record := &v1.PublicationFile{
		PublicationVersionId: version.GetId(),
		Sha256:               digest,
		Name:                 req.GetName(),
		Id:                   store.NewID(store.PublicationFileID),
		Recorded:             timestamppb.New(h.now()),
		AuthorId:             id,
	}
	content, err := store.FileSealSet(record)
	if err != nil {
		return nil, mapErr(err)
	}
	if record.Seal, err = signing.Seal(h.institution, h.rpID, content, record.GetRecorded().AsTime()); err != nil {
		return nil, mapErr(err)
	}
	err = fs.CreatePublicationFile(ctx, record)
	if store.KindOf(err) == store.AlreadyExists {
		files, lerr := fs.ListPublicationFiles(ctx, version.GetPublicationId())
		if lerr != nil {
			return nil, mapErr(lerr)
		}
		for _, f := range files {
			if f.GetPublicationVersionId() == version.GetId() && f.GetSha256() == digest {
				return f, nil
			}
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// GetPublicationFile answers the file's bytes as a PDF.
func (h *Handlers) GetPublicationFile(ctx context.Context, req *v1.PublicationFileGetRequest) (*httpbody.HttpBody, error) {
	b, berr := h.bytesStore()
	if berr != nil {
		return nil, berr
	}
	fs, ferr := h.fileStore()
	if ferr != nil {
		return nil, ferr
	}
	file, err := fs.GetPublicationFile(ctx, req.GetPublicationId(), req.GetPublicationFileId())
	if err != nil {
		return nil, mapErr(err)
	}
	body, err := b.GetBytes(ctx, file.GetSha256())
	if store.KindOf(err) == store.NotFound {
		// The bytes are held before the record names them, so their absence is
		// the server's fault and not the client's.
		return nil, internal(err)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &httpbody.HttpBody{ContentType: "application/pdf", Data: body}, nil
}

// fileStore is the backend holding files' records, or a 503 if none does.
func (h *Handlers) fileStore() (store.Files, *server.Error) {
	if h.files == nil {
		return nil, unavailable("no store for files' records is configured", nil)
	}
	return h.files, nil
}

// bytesStore is the backend holding files' bytes, or a 503 if none does.
func (h *Handlers) bytesStore() (store.Bytes, *server.Error) {
	if h.bytes == nil {
		return nil, unavailable("no store for files' bytes is configured", nil)
	}
	return h.bytes, nil
}
