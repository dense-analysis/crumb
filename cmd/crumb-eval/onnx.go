//go:build cgo

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	ort "github.com/yalue/onnxruntime_go"
)

// cpuEncoder shares the verified byte-pair vocabulary and INT8 graph across summaries.
type cpuEncoder struct {
	tokens  *bpeTokenizer               // Vocabulary and merge ranks for the pinned encoder.
	session *ort.DynamicAdvancedSession // CPU graph accepting variable length token sequences.
}

// start prepares local assets and opens one native ONNX session on the first cache miss.
func (m *embeddings) start(ctx context.Context) error {
	library, err := runtimeLibrary(ctx, m.dir)
	if err != nil {
		return fmt.Errorf("ONNX Runtime: %w", err)
	}
	if err := tokenizer.load(ctx, m.dir, modelBase); err != nil {
		return err
	}
	tokens, err := loadTokenizer(filepath.Join(m.dir, tokenizer.name))
	if err != nil {
		return err
	}
	if err := m.prepareGraph(ctx); err != nil {
		return err
	}
	ort.SetSharedLibraryPath(library)
	if err := ort.InitializeEnvironment(ort.WithLogLevelError()); err != nil {
		return fmt.Errorf("initialize ONNX Runtime: %w", err)
	}
	session, err := openGraph(filepath.Join(m.dir, int8Model.name))
	if err != nil {
		_ = ort.DestroyEnvironment()
		return fmt.Errorf("open ONNX graph: %w", err)
	}
	m.session = &cpuEncoder{tokens: tokens, session: session}
	return nil
}

// openGraph enables precise signed INT8 matrix products on CPUs susceptible to saturation.
func openGraph(path string) (*ort.DynamicAdvancedSession, error) {
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer func() { _ = options.Destroy() }()
	if err := options.SetIntraOpNumThreads(4); err != nil {
		return nil, err
	}
	if err := options.AddSessionConfigEntry("session.x64quantprecision", "1"); err != nil {
		return nil, err
	}
	return ort.NewDynamicAdvancedSession(path,
		[]string{"input_ids", "attention_mask"},
		[]string{"last_hidden_state"}, options)
}

// encode returns the CLS vector for a single unpadded token sequence.
func (e *cpuEncoder) encode(ctx context.Context, text string) ([]float32, error) {
	ids := e.tokens.encode(text)
	n := int64(len(ids))
	input, err := ort.NewTensor(ort.NewShape(1, n), ids)
	if err != nil {
		return nil, err
	}
	defer func() { _ = input.Destroy() }()
	mask, err := ort.NewEmptyTensor[int64](ort.NewShape(1, n))
	if err != nil {
		return nil, err
	}
	defer func() { _ = mask.Destroy() }()
	for i := range mask.GetData() {
		mask.GetData()[i] = 1
	}
	hidden, err := ort.NewEmptyTensor[float32](ort.NewShape(1, n, dimensions))
	if err != nil {
		return nil, err
	}
	defer func() { _ = hidden.Destroy() }()
	if err := e.run(ctx, []ort.Value{input, mask}, []ort.Value{hidden}); err != nil {
		return nil, err
	}
	return slices.Clone(hidden.GetData()[:dimensions]), nil
}

// run interrupts native inference on cancellation before releasing the run options.
func (e *cpuEncoder) run(ctx context.Context, inputs, outputs []ort.Value) error {
	opts, err := ort.NewRunOptions()
	if err != nil {
		return err
	}
	defer func() { _ = opts.Destroy() }()
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = opts.Terminate()
		close(done)
	})
	err = e.session.RunWithOptions(inputs, outputs, opts)
	if !stop() {
		<-done
		return ctx.Err()
	}
	return err
}

// close releases the graph before unloading ONNX Runtime.
func (e *cpuEncoder) close() {
	_ = e.session.Destroy()
	_ = ort.DestroyEnvironment()
}
