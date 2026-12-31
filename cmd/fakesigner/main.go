// fakesigner 는 도우미(signer)의 시험용 대역이다. Apple 에 묻지 않는다. 쓰는 법은 internal/fakephone/signer.go 에 있다.
package main

import (
	"os"

	"movebox/internal/fakephone"
)

func main() { os.Exit(fakephone.Signer(os.Getenv("MOVEBOX_FAKE_SIGNER"), os.Stdin, os.Stdout)) }
