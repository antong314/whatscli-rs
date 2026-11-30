package translate

// The llama.cpp build this package links needs ggml's Metal and BLAS
// backends, which the app gets from the transcribe package's cgo flags.
// Import it here too so the package's tests link on their own.
import _ "github.com/antong314/whatscli-rs/backend/transcribe"
