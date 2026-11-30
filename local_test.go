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
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type LocalTestSuite struct {
	suite.Suite
	LocalFilesystemBackend *LocalFilesystemBackend
	BrokenTempDirectory    string
}

func (suite *LocalTestSuite) SetupSuite() {
	timestamp := time.Now().Format("20060102150405")
	suite.BrokenTempDirectory = fmt.Sprintf("../../.test/storage-local/%s-broken", timestamp)
	defer os.RemoveAll(suite.BrokenTempDirectory)
	backend := NewLocalFilesystemBackend(suite.BrokenTempDirectory)
	suite.LocalFilesystemBackend = backend
}

func (suite *LocalTestSuite) TestListObjects() {
	_, err := suite.LocalFilesystemBackend.ListObjects("")
	suite.Nil(err, "list objects does not return error if dir does not exist")
}

func (suite *LocalTestSuite) TestGetObject() {
	_, err := suite.LocalFilesystemBackend.GetObject("this-file-cannot-possibly-exist.tgz")
	suite.NotNil(err, "cannot get objects with bad path")
}

func (suite *LocalTestSuite) TestPutObjectWithNonExistentPath() {
	err := suite.LocalFilesystemBackend.PutObject("testdir/test/test.tgz", []byte("test content"))
	suite.Nil(err)
}

func (suite *LocalTestSuite) newBackend() *LocalFilesystemBackend {
	return NewLocalFilesystemBackend(suite.T().TempDir())
}

func (suite *LocalTestSuite) TestPutObjectLeavesNoStagedFiles() {
	backend := suite.newBackend()
	suite.Nil(backend.PutObject("repo/test-1.0.0.tgz", []byte("one")))
	suite.Nil(backend.PutObject("repo/test-1.0.0.tgz", []byte("two")))

	object, err := backend.GetObject("repo/test-1.0.0.tgz")
	suite.Nil(err)
	suite.Equal("two", string(object.Content))

	info, err := os.Stat(filepath.Join(backend.RootDirectory, "repo/test-1.0.0.tgz"))
	suite.Nil(err)
	suite.Equal(os.FileMode(0644), info.Mode().Perm())

	staged, err := os.ReadDir(filepath.Join(backend.RootDirectory, tempDirName))
	suite.Nil(err, "staging directory is created by PutObject")
	suite.Empty(staged, "nothing is left behind after a successful put")
}

func (suite *LocalTestSuite) TestPutObjectRecreatesStagingDirectory() {
	backend := suite.newBackend()
	suite.Nil(backend.PutObject("a.tgz", []byte("a")))
	suite.Nil(os.RemoveAll(filepath.Join(backend.RootDirectory, tempDirName)))
	suite.Nil(backend.PutObject("b.tgz", []byte("b")))

	objects, err := backend.ListObjects("")
	suite.Nil(err)
	suite.Len(objects, 2, "the staging directory is never listed as an object")
}

func (suite *LocalTestSuite) TestFailedPutKeepsExistingObjectAndCleansUp() {
	backend := suite.newBackend()
	suite.Nil(backend.PutObject("dir/inside.tgz", []byte("kept")))

	// a directory sits where the object should go, so the final rename fails
	suite.NotNil(backend.PutObject("dir", []byte("nope")))

	object, err := backend.GetObject("dir/inside.tgz")
	suite.Nil(err)
	suite.Equal("kept", string(object.Content))
	staged, err := os.ReadDir(filepath.Join(backend.RootDirectory, tempDirName))
	suite.Nil(err)
	suite.Empty(staged, "a failed put removes its staged file")
}

func (suite *LocalTestSuite) TestConcurrentReadersNeverSeePartialObject() {
	backend := suite.newBackend()
	first := bytes.Repeat([]byte("a"), 1<<20)
	second := bytes.Repeat([]byte("b"), 1<<20)
	suite.Nil(backend.PutObject("big.tgz", first))

	done := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var bad int
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				object, err := backend.GetObject("big.tgz")
				if err != nil || (!bytes.Equal(object.Content, first) && !bytes.Equal(object.Content, second)) {
					mu.Lock()
					bad++
					mu.Unlock()
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		content := first
		if i%2 == 0 {
			content = second
		}
		suite.Nil(backend.PutObject("big.tgz", content))
	}
	close(done)
	wg.Wait()
	suite.Zero(bad, "readers saw a truncated or mixed object")
}

func TestLocalStorageTestSuite(t *testing.T) {
	suite.Run(t, new(LocalTestSuite))
}
