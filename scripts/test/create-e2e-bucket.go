// Creates the bucket used by the isolated browser tests.
package main

import (
	"context"
	"log"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func main() {
	client, err := minio.New("localhost:58333", &minio.Options{
		Creds:  credentials.NewStaticV4("testadmin", "testsecret", ""),
		Secure: false, Region: "us-east-1",
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for {
		exists, err := client.BucketExists(ctx, "e2e")
		if err == nil {
			if exists {
				return
			}
			if err = client.MakeBucket(ctx, "e2e", minio.MakeBucketOptions{Region: "us-east-1"}); err == nil {
				return
			}
		}
		if ctx.Err() != nil {
			log.Fatalf("creating test bucket: %v", err)
		}
		time.Sleep(time.Second)
	}
}
