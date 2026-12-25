package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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

func TestClangdCUDACommandRespectsDotClangdAndBuildCDB(t *testing.T) {
	t.Setenv("CUDA_PATH", "")
	dir := t.TempDir()
	agileDir := filepath.Join(dir, "src", "competitors", "AGILE")
	buildDir := filepath.Join(dir, "build")
	if err := os.MkdirAll(agileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dotClangd := "CompileFlags:\n  CompilationDatabase: build\n  Add:\n    - --cuda-path=/usr/local/cuda-12.9\n"
	if err := os.WriteFile(filepath.Join(dir, ".clangd"), []byte(dotClangd), 0o644); err != nil {
		t.Fatal(err)
	}
	cuAbs := filepath.Join(agileDir, "agile_transport.cu")
	cuhAbs := filepath.Join(agileDir, "agile_transport.cuh")
	db := `[{"directory":` + jsonString(buildDir) + `,"file":` + jsonString(cuAbs) + `,"command":"/usr/local/cuda/bin/nvcc -Iinc -std=c++17 -x cu -c ` + filepath.ToSlash(cuAbs) + ` -o out.o"}]`
	if err := os.WriteFile(filepath.Join(buildDir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	if args, _, need := mgr.clangdCUDACommand(".", "src/competitors/AGILE/agile_transport.cu", cuAbs); need {
		t.Fatalf(".cu with build/compile_commands.json should not be overlaid; got %q", args)
	}
	if args, _, need := mgr.clangdCUDACommand(".", "src/competitors/AGILE/agile_transport.cuh", cuhAbs); need {
		t.Fatalf(".cuh with CUDA CDB should let clangd interpolate; got %q", args)
	}
}

func TestClangdCUDACommandStandaloneCUAndDotClangdXCuda(t *testing.T) {
	t.Setenv("CUDA_PATH", "")
	t.Setenv("CUDA_HOME", "")
	t.Setenv("CUDA_ROOT", "")
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	cuAbs := lt.RelToAbs("kernel.cu")
	if args, _, need := mgr.clangdCUDACommand(".", "kernel.cu", cuAbs); need {
		t.Fatalf("standalone .cu without CUDA_PATH/compile_flags should not overlay; got %q", args)
	}
	cuhAbs := lt.RelToAbs("kernel.cuh")
	if _, _, need := mgr.clangdCUDACommand(".", "kernel.cuh", cuhAbs); !need {
		t.Fatalf("standalone .cuh without CDB or .clangd should overlay -x cuda")
	}

	if err := os.WriteFile(filepath.Join(dir, ".clangd"), []byte("CompileFlags:\n  Add:\n    - -x\n    - cuda\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if args, _, need := mgr.clangdCUDACommand(".", "kernel.cuh", cuhAbs); need {
		t.Fatalf(".cuh with .clangd -x cuda should not overlay; got %q", args)
	}
}

func TestClangdRootIgnoresSubdirCMakeLists(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "src", "competitors", "AGILE")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".clangd"), []byte("CompileFlags:\n  CompilationDatabase: build\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "CMakeLists.txt"), []byte("project(agile)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	spec, ok := SpecForLanguage("cpp")
	if !ok {
		t.Fatal("missing cpp spec")
	}
	rootRel, _ := mgr.findRoot(spec, lt.RelURI("src/competitors/AGILE/agile_transport.cu"))
	if rootRel != "." {
		t.Fatalf("findRoot = %q, want %q", rootRel, ".")
	}
}

func TestPickBestClangdAndParseVersion(t *testing.T) {
	out := strings.Join([]string{
		"/usr/bin/clangd\tUbuntu clangd version 14.0.0-1ubuntu1.1",
		"/usr/bin/clangd-20\tUbuntu clangd version 20.1.8 (++20250708)",
		"/usr/lib/llvm-14/bin/clangd\tUbuntu clangd version 14.0.0-1ubuntu1.1",
		"/usr/lib/llvm-20/bin/clangd\tUbuntu clangd version 20.1.8 (++20250708)",
	}, "\n")
	if got := pickBestClangd(out); got != "/usr/bin/clangd-20" {
		t.Fatalf("pickBestClangd = %q, want /usr/bin/clangd-20", got)
	}
	newerDefault := "/usr/local/bin/clangd\tclangd version 22.0.1\n/usr/bin/clangd-18\tUbuntu clangd version 18.1.3\n"
	if got := pickBestClangd(newerDefault); got != "/usr/local/bin/clangd" {
		t.Fatalf("pickBestClangd(newer default) = %q, want /usr/local/bin/clangd", got)
	}
}

type fakePOSIXProbeTransport struct {
	transport.Transport
	probeOut string
	runs     int
}

func (f *fakePOSIXProbeTransport) RootAbs() string { return "/home/user/proj" }
func (f *fakePOSIXProbeTransport) Run(_ context.Context, _, name string, _ ...string) ([]byte, error) {
	f.runs++
	if name == "sh" {
		return []byte(f.probeOut), nil
	}
	return nil, os.ErrNotExist
}

func TestResolveClangdCommandOnPOSIXAndOverride(t *testing.T) {
	ft := &fakePOSIXProbeTransport{
		probeOut: "/usr/bin/clangd\tUbuntu clangd version 14.0.0\n/usr/bin/clangd-20\tUbuntu clangd version 20.1.8\n",
	}
	mgr := NewManager(ft)
	spec, _ := SpecForLanguage("cpp")
	if got := mgr.commandFor(spec); got != "/usr/bin/clangd-20" {
		t.Fatalf("commandFor(clangd) = %q, want /usr/bin/clangd-20", got)
	}
	// Cached on second lookup.
	if got := mgr.commandFor(spec); got != "/usr/bin/clangd-20" || ft.runs != 1 {
		t.Fatalf("second commandFor = %q runs=%d, want cached runs=1", got, ft.runs)
	}
	mgr.SetCommandOverride(map[string]string{"clangd": "/opt/llvm/bin/clangd"})
	if got := mgr.commandFor(spec); got != "/opt/llvm/bin/clangd" {
		t.Fatalf("override commandFor = %q, want /opt/llvm/bin/clangd", got)
	}
}

// flakyPOSIXProbeTransport simulates a POSIX host whose clangd probe
// can fail transiently and can be gated to test single-flight.
type flakyPOSIXProbeTransport struct {
	transport.Transport
	mu       sync.Mutex
	runs     int
	fail     bool
	probeOut string
	started  chan struct{}
	gate     chan struct{}
}

func (f *flakyPOSIXProbeTransport) RootAbs() string { return "/home/user/proj" }
func (f *flakyPOSIXProbeTransport) Run(ctx context.Context, _, name string, _ ...string) ([]byte, error) {
	f.mu.Lock()
	f.runs++
	fail := f.fail
	started, gate := f.started, f.gate
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fail {
		return nil, errors.New("probe timed out")
	}
	if name == "sh" {
		return []byte(f.probeOut), nil
	}
	return nil, os.ErrNotExist
}

func (f *flakyPOSIXProbeTransport) runCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs
}

func TestResolveClangdProbeRetriesAfterTransientFailure(t *testing.T) {
	ft := &flakyPOSIXProbeTransport{
		probeOut: "/usr/bin/clangd-20\tUbuntu clangd version 20.1.8\n",
		fail:     true,
	}
	mgr := NewManager(ft)
	if got := mgr.resolveClangdCommand(); got != "" {
		t.Fatalf("failed probe = %q, want empty", got)
	}
	ft.mu.Lock()
	ft.fail = false
	ft.mu.Unlock()
	if got := mgr.resolveClangdCommand(); got != "/usr/bin/clangd-20" {
		t.Fatalf("retry after failure = %q, want /usr/bin/clangd-20", got)
	}
	if got := mgr.resolveClangdCommand(); got != "/usr/bin/clangd-20" {
		t.Fatalf("cached probe = %q, want /usr/bin/clangd-20", got)
	}
	if runs := ft.runCount(); runs != 2 {
		t.Fatalf("probe runs = %d, want 2 (failed + successful retry, then cached)", runs)
	}
}

func TestResolveClangdProbeSingleflight(t *testing.T) {
	ft := &flakyPOSIXProbeTransport{
		probeOut: "/usr/bin/clangd-20\tUbuntu clangd version 20.1.8\n",
		started:  make(chan struct{}, 1),
		gate:     make(chan struct{}),
	}
	mgr := NewManager(ft)
	var wg sync.WaitGroup
	results := make([]string, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = mgr.resolveClangdCommand()
		}(i)
	}
	select {
	case <-ft.started:
	case <-time.After(2 * time.Second):
		t.Fatal("probe never started")
	}
	close(ft.gate)
	wg.Wait()
	if runs := ft.runCount(); runs != 1 {
		t.Fatalf("probe runs = %d, want 1 (single-flight)", runs)
	}
	for i, r := range results {
		if r != "/usr/bin/clangd-20" {
			t.Fatalf("results[%d] = %q, want /usr/bin/clangd-20", i, r)
		}
	}
}

type readCountingTransport struct {
	transport.Transport
	reads int
}

func (r *readCountingTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	r.reads++
	return r.Transport.Read(ctx, rel)
}

func TestClangdConfigAndCDBCacheAvoidsRepeatedReads(t *testing.T) {
	dir := t.TempDir()
	buildDir := filepath.Join(dir, "build")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".clangd"), []byte("CompileFlags:\n  CompilationDatabase: build\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cu1 := filepath.Join(dir, "a.cu")
	cu2 := filepath.Join(dir, "b.cu")
	db := `[{"directory":` + jsonString(buildDir) + `,"file":` + jsonString(cu1) + `,"command":"nvcc -x cu -c ` + filepath.ToSlash(cu1) + `"}]`
	if err := os.WriteFile(filepath.Join(buildDir, "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt := &readCountingTransport{Transport: lt}
	mgr := NewManager(rt)
	srv := &server{spec: Spec{Name: "clangd"}, rootRel: "."}

	if _, _, need := mgr.clangdCUDACommandFor(srv, ".", "a.cu", cu1); need {
		t.Fatal("a.cu should not need overlay")
	}
	firstReads := rt.reads
	if firstReads == 0 {
		t.Fatal("expected initial config/CDB reads")
	}
	if _, _, need := mgr.clangdCUDACommandFor(srv, ".", "b.cu", cu2); need {
		t.Fatal("b.cu should not need overlay")
	}
	if rt.reads != firstReads {
		t.Fatalf("second file read count = %d, want cached %d", rt.reads, firstReads)
	}
	srv.invalidateClangdCache()
	if _, _, need := mgr.clangdCUDACommandFor(srv, ".", "b.cu", cu2); need {
		t.Fatal("b.cu after invalidate should not need overlay")
	}
	if rt.reads <= firstReads {
		t.Fatalf("cache did not reload after invalidate: reads=%d", rt.reads)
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

func TestClangdProbesCancelWithManagerClose(t *testing.T) {
	ft := &flakyPOSIXProbeTransport{
		probeOut: "/usr/bin/clangd-20\tUbuntu clangd version 20.1.8\n",
		started:  make(chan struct{}, 1),
		gate:     make(chan struct{}),
	}
	mgr := NewManager(ft)
	done := make(chan string, 1)
	go func() {
		done <- mgr.resolveClangdCommand()
	}()
	select {
	case <-ft.started:
	case <-time.After(2 * time.Second):
		t.Fatal("clangd probe never started")
	}
	mgr.Close()
	select {
	case got := <-done:
		if got != "" {
			t.Fatalf("cancelled clangd probe = %q, want empty", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resolveClangdCommand did not unblock on Manager.Close")
	}

	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	rc := &readCountingTransport{Transport: lt}
	mgr2 := NewManager(rc)
	mgr2.Close()
	_ = mgr2.readClangdConfig("a/b/c/kernel.cuh")
	if rc.reads != 0 {
		t.Fatalf("readClangdConfig issued %d reads after Manager.Close, want 0", rc.reads)
	}
	if _, ok := mgr2.findCompileCommands("a/b", clangdConfig{}); ok || rc.reads != 0 {
		t.Fatalf("findCompileCommands issued %d reads after Manager.Close, want 0", rc.reads)
	}
	if flags := mgr2.readCompileFlags("."); len(flags) != 0 {
		t.Fatalf("readCompileFlags after Manager.Close = %v, want empty", flags)
	}
}
