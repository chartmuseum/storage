/*
Copyright The Helm Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package storage

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	gcs "cloud.google.com/go/storage"
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tencentyun/cos-go-sdk-v5"
	"google.golang.org/api/option"
)

func TestListObjectsDirectoryPrefix(t *testing.T) {
	const (
		filename = "chart-1.0.0.tgz"
		listXML  = `<ListBucketResult>
  <IsTruncated>false</IsTruncated>
  <Contents><Key>%s</Key><LastModified>2025-01-01T00:00:00Z</LastModified></Contents>
  <Contents><Key>%s</Key><LastModified>2025-01-01T00:00:00Z</LastModified></Contents>
</ListBucketResult>`
		listJSON = `{"items":[{"name":%q},{"name":%q}]}`
	)

	tests := []struct {
		name       string
		base       string
		repo       string
		wantPrefix string
	}{
		{name: "bucket_root"},
		{name: "configured_root", base: "charts", wantPrefix: "charts/"},
		{name: "tenant", repo: "team", wantPrefix: "team/"},
		{name: "nested_tenant", base: "charts", repo: "team/project", wantPrefix: "charts/team/project/"},
	}

	providers := []struct {
		name        string
		contentType string
		response    string
		newBackend  func(t *testing.T, server *httptest.Server, base string) Backend
	}{
		{
			name:        "s3",
			contentType: "application/xml",
			response:    listXML,
			newBackend: func(t *testing.T, server *httptest.Server, base string) Backend {
				sess, err := session.NewSession(&aws.Config{
					Credentials:      credentials.AnonymousCredentials,
					Endpoint:         aws.String(server.URL),
					HTTPClient:       server.Client(),
					MaxRetries:       aws.Int(0),
					Region:           aws.String("us-east-1"),
					S3ForcePathStyle: aws.Bool(true),
				})
				require.NoError(t, err)
				return AmazonS3Backend{Bucket: "charts", Client: s3.New(sess), Prefix: base}
			},
		},
		{
			name:        "gcs",
			contentType: "application/json",
			response:    listJSON,
			newBackend: func(t *testing.T, server *httptest.Server, base string) Backend {
				ctx := t.Context()
				client, err := gcs.NewClient(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
				require.NoError(t, err)
				t.Cleanup(func() { assert.NoError(t, client.Close()) })
				return GoogleCSBackend{Prefix: base, Client: client.Bucket("charts"), Context: ctx}
			},
		},
		{
			name:        "tencent",
			contentType: "application/xml",
			response:    listXML,
			newBackend: func(t *testing.T, server *httptest.Server, base string) Backend {
				endpoint, err := url.Parse(server.URL)
				require.NoError(t, err)
				client := cos.NewClient(&cos.BaseURL{BucketURL: endpoint}, server.Client())
				return TencentCloudCOSBackend{Bucket: client.Bucket, Prefix: base}
			},
		},
	}

	for _, provider := range providers {
		t.Run(provider.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						assert.Equal(t, tt.wantPrefix, r.URL.Query().Get("prefix"), "listing request prefix")
						w.Header().Set("Content-Type", provider.contentType)
						_, err := fmt.Fprintf(w, provider.response, tt.wantPrefix+filename, tt.wantPrefix+"archive/"+filename)
						assert.NoError(t, err)
					}))
					t.Cleanup(server.Close)

					backend := provider.newBackend(t, server, tt.base)
					objects, err := backend.ListObjects(tt.repo)
					require.NoError(t, err)
					require.Len(t, objects, 1, "listing should contain only direct children")
					assert.Equal(t, filename, objects[0].Path)
				})
			}
		})
	}
}
