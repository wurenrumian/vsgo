package lsp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func TestSplitShellWords(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`clang -xc++ -Iinc kernel.cuh`, []string{"clang", "-xc++", "-Iinc", "kernel.cuh"}},
		{`"C:\Program Files\LLVM\bin\clang" -DNAME="a b" "dir with space/x.cuh"`, []string{`C:\Program Files\LLVM\bin\clang`, `-DNAME=a b`, `dir with space/x.cuh`}},
		{`clang++ -I'my dir' -o out.obj kernel.cuh`, []string{"clang++", "-Imy dir", "-o", "out.obj", "kernel.cuh"}},
	}
	for _, c := range cases {
		if got := splitShellWords(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitShellWords(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestClangdCUDACommandFallbackFlags(t *testing.T) {
	t.Setenv("CUDA_PATH", "")
	t.Setenv("CUDA_HOME", "")
	t.Setenv("CUDA_ROOT", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compile_flags.txt"), []byte("-std=c++17\n-Iinclude\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	for _, name := range []string{"src/kernel.cuh", "src/kernel.cu"} {
		abs := lt.RelToAbs(name)
		args, wd, need := mgr.clangdCUDACommand(".", name, abs)
		want := []string{"clang", "-x", "cuda", "-std=c++17", "-Iinclude", "--", abs}
		if !need || !reflect.DeepEqual(args, want) {
			t.Fatalf("%s command = %q need=%v, want %q", name, args, need, want)
		}
		if wd != lt.RelToAbs("src") {
			t.Fatalf("%s working dir = %q, want %q", name, wd, lt.RelToAbs("src"))
		}
	}
	t.Setenv("CUDA_PATH", `E:\NVIDIA\CUDA\v12.8`)
	abs := lt.RelToAbs("src/kernel.cu")
	args, _, need := mgr.clangdCUDACommand(".", "src/kernel.cu", abs)
	want := []string{"clang", "-x", "cuda", `--cuda-path=E:\NVIDIA\CUDA\v12.8`, "-std=c++17", "-Iinclude", "--", abs}
	if !need || !reflect.DeepEqual(args, want) {
		t.Fatalf("CUDA_PATH command = %q need=%v, want %q", args, need, want)
	}
}

func TestClangdCUDACommandMergesCompileCommands(t *testing.T) {
	t.Setenv("CUDA_PATH", "")
	dir := t.TempDir()
	abs := filepath.Join(dir, "src", "kernel.cuh")
	db := `[{"directory":` + jsonString(dir) + `,"file":"src/kernel.cuh","arguments":["clang++","-std=c++17","-Iinc","-c","src/kernel.cuh","-o","out.o"]}]`
	if err := os.WriteFile(filepath.Join(dir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	args, wd, need := mgr.clangdCUDACommand(".", "src/kernel.cuh", abs)
	want := []string{"clang++", "-std=c++17", "-Iinc", "-c", "-x", "cuda", "src/kernel.cuh", "-o", "out.o"}
	if !need || !reflect.DeepEqual(args, want) {
		t.Fatalf("command = %q need=%v, want %q", args, need, want)
	}
	if wd != dir {
		t.Fatalf("working dir = %q, want %q", wd, dir)
	}
}

func TestClangdCUDACommandSkipsExistingCUDAFlag(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.Join(dir, "kernel.cuh")
	db := `[{"directory":` + jsonString(dir) + `,"file":"kernel.cuh","command":"clang -x cuda kernel.cuh"}]`
	if err := os.WriteFile(filepath.Join(dir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	if args, _, need := mgr.clangdCUDACommand(".", "kernel.cuh", abs); need {
		t.Fatalf("existing -x cuda entry should not need overlay; got %q", args)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

type cudaTestDoc struct {
	uri string
	buf *editor.Buffer
}

func (d *cudaTestDoc) URI() string               { return d.uri }
func (d *cudaTestDoc) LanguageID() string        { return "cpp" }
func (d *cudaTestDoc) Snapshot() editor.Snapshot { return d.buf.Snapshot() }

// Real clangd: opening a .cuh file must not fail with
// fe_expected_compiler_job (clang has no built-in .cuh extension).
func TestClangdCUDAHeaderIntegration(t *testing.T) {
	if _, err := exec.LookPath("clangd"); err != nil {
		t.Skip("clangd not on PATH")
	}
	dir := t.TempDir()
	src := "struct Vec { float x; };\n__device__ int add(Vec a);\n"
	if err := os.WriteFile(filepath.Join(dir, "kernel.cuh"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kernel.cuh", "kernel.cu"} {
		t.Run(name, func(t *testing.T) {
			if name == "kernel.cu" {
				if err := os.WriteFile(filepath.Join(dir, "kernel.cu"), []byte(src), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			buf := editor.NewBuffer(src)
			doc := &cudaTestDoc{uri: lt.RelURI(name), buf: buf}
			mgr := NewManager(lt)
			mgr.Logf = t.Logf
			diagCh := make(chan []string, 8)
			mgr.OnDiagnostics = func(_ string, diags []editor.Diagnostic, codes []string) {
				select {
				case diagCh <- codes:
				default:
				}
			}
			defer mgr.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Track(doc)
			go mgr.SyncLoop(ctx)

			deadline := time.After(20 * time.Second)
			for {
				select {
				case codes := <-diagCh:
					for _, code := range codes {
						if code == "fe_expected_compiler_job" {
							t.Fatalf("clangd rejected %s: %v", name, codes)
						}
					}
					return
				case <-deadline:
					t.Fatalf("no clangd diagnostics for %s within 20s", name)
				}
			}
		})
	}
}
