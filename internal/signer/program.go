//go:build signer

package signer

import _ "embed"

// 도우미는 signer 폴더에서 `cargo build --release` 로 만들어 이 자리에 놓는다. GitHub Actions 가 한다.
//
//go:embed signer.exe
var program []byte
