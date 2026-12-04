package response

import ()

type ObjectUploadResponse struct {
	ObjectID     int    `json:"object_id"`
	PresignedURL string `json:"presigned_url"`
}
