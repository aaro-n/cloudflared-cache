package main

import (
	"errors"
	"fmt"
	"io"
	"reflect"
)

func cmdVerify(args []string, stdout, stderr io.Writer) error {
	var recordPath, manifestPath, manifestSHA, binaryPath, imageIdentityPath string
	fs := newFlagSet("verify", stderr)
	fs.StringVar(&recordPath, "record", "", "candidate-record-v2 path")
	fs.StringVar(&manifestPath, "manifest", "", "final build-manifest.json path")
	fs.StringVar(&manifestSHA, "manifest-sha256", "", "SHA-256 of final build-manifest.json bytes")
	fs.StringVar(&binaryPath, "binary", "", "collected binary path")
	fs.StringVar(&imageIdentityPath, "image-identity", "", "image-identity-record-v2 path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if recordPath == "" {
		return errors.New("-record is required")
	}
	assetCount := 0
	for _, v := range []string{manifestPath, manifestSHA, binaryPath, imageIdentityPath} {
		if v != "" {
			assetCount++
		}
	}
	if assetCount != 0 && assetCount != 4 {
		return errors.New("asset flags -manifest, -manifest-sha256, -binary and -image-identity must be provided together")
	}

	rec, _, err := readCandidateRecordV2(recordPath)
	if err != nil {
		return err
	}
	assetsVerified := false
	if assetCount == 4 {
		assets, err := verifyAssets(manifestPath, manifestSHA, binaryPath, imageIdentityPath)
		if err != nil {
			return err
		}
		id, err := buildIdentity(assets, rec.Identity.CandidateVersion)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(id, rec.Identity) {
			return errors.New("candidate identity does not match verified assets")
		}
		if identitySHA(id) != rec.IdentitySHA256 {
			return errors.New("identity_sha256 does not match verified assets")
		}
		assetsVerified = true
	}

	fmt.Fprintf(stdout, "{\"record_valid\":true,\"assets_verified\":%t}\n", assetsVerified)
	return nil
}
