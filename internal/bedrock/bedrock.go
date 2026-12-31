// Package bedrock is the provider adapter for Amazon Bedrock: chat through Converse and ConverseStream (system
// prompt with a cache point, messages, tools, structured output and effort through outputConfig, a thinking budget
// for Anthropic models), embeddings through InvokeModel (Titan Text Embeddings v2 and Cohere Embed), requests
// signed with SigV4 from the AWS default credential chain. It decides through structured generate.
package bedrock

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	commonv1 "github.com/gstamatakis95/argus-knowledge-base/gen/go/argus/common/v1"
	gatewayv1 "github.com/gstamatakis95/argus-knowledge-base/gen/go/argus/llmgateway/v1"
	"github.com/gstamatakis95/argus-knowledge-base/ports/llmgateway"
	"github.com/gstamatakis95/argus-knowledge-base/ports/llmgateway/providers"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// Config registers one way to Bedrock, as under models.providers of core: a name, limits, and the models it may use.
// What only Bedrock needs stands beside that. There can be any number of them, such as one for each region.
type Config struct {
	*gatewayv1.ProviderInfo
	Region      string
	ModelPrefix string // put before the id of a Claude model that has nothing before it
	EmbedDim    int    // the length of a vector
}

// UnmarshalYAML reads what core knows of a provider under its names, and the rest beside it.
func (c *Config) UnmarshalYAML(n *yaml.Node) error {
	var own struct {
		Region      string         `yaml:"region"`
		ModelPrefix string         `yaml:"model_prefix"`
		EmbedDim    int            `yaml:"embed_dim"`
		Rest        map[string]any `yaml:",inline"`
	}
	if err := n.Decode(&own); err != nil {
		return err
	}
	b, err := json.Marshal(own.Rest)
	if err != nil {
		return err
	}
	*c = Config{ProviderInfo: &gatewayv1.ProviderInfo{}, Region: own.Region, EmbedDim: own.EmbedDim,
		ModelPrefix: own.ModelPrefix}
	if err := protojson.Unmarshal(b, c.ProviderInfo); err != nil {
		return fmt.Errorf("line %d: bedrock: %w", n.Line, err)
	}
	return nil
}

// Check refuses registrations that cannot work.
func Check(all []Config) error {
	seen := map[string]bool{}
	for _, c := range all {
		p := c.registered("anthropic")
		if err := providers.Check(p); err != nil {
			return fmt.Errorf("bedrock: %w", err)
		}
		if c.Region == "" {
			return fmt.Errorf("bedrock: %s needs a region", p.GetName())
		}
		if seen[p.GetName()] {
			return fmt.Errorf("bedrock: two are called %q, give one another name", p.GetName())
		}
		seen[p.GetName()] = true
	}
	return nil
}

// Client is the part of the Bedrock runtime client the adapter uses.
type Client interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (
		*bedrockruntime.ConverseOutput, error)
	ConverseStream(ctx context.Context, in *bedrockruntime.ConverseStreamInput,
		opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseStreamOutput, error)
	InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (
		*bedrockruntime.InvokeModelOutput, error)
}

// Provider calls Bedrock.
type Provider struct {
	cfg    Config
	client Client
}

// New loads the AWS default credential chain for the region and makes the provider. The SDK does not retry: the
// service's hooks do, so that a retry is counted and can fall back to another provider.
func New(ctx context.Context, cfg Config, opts ...func(*awsconfig.LoadOptions) error) (*Provider, error) {
	if cfg.Region != "" {
		opts = append(opts, awsconfig.WithRegion(cfg.Region))
	}
	creds, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}
	c := bedrockruntime.NewFromConfig(creds, func(o *bedrockruntime.Options) {
		o.RetryMaxAttempts = 1
		if cfg.GetUrl() != "" {
			o.BaseEndpoint = aws.String(cfg.GetUrl())
		}
	})
	return WithClient(cfg, c), nil
}

// WithClient makes the provider on a given client.
func WithClient(cfg Config, c Client) *Provider {
	cfg.ProviderInfo = cfg.registered(kind)
	return &Provider{cfg: cfg, client: c}
}

// kind is what people see as the kind of the provider, which is also its name when it has no other.
const kind = "bedrock"

// titan makes vectors when no models are registered.
const titan = "amazon.titan-embed-text-v2:0"

// registered completes a registration. Without models it has those of Claude and one for vectors. What everybody knows
// of a Claude model, such as its price, is filled in, and its id gets the prefix that Bedrock wants.
func (c Config) registered(as string) *gatewayv1.ProviderInfo {
	p := &gatewayv1.ProviderInfo{}
	if c.ProviderInfo != nil {
		p = proto.CloneOf(c.ProviderInfo)
	}
	all := len(p.GetModels()) == 0
	p.Kind = "anthropic"
	p = providers.Known(p)
	p.Kind, p.Name = as, cmp.Or(p.GetName(), kind)
	if all {
		p.Models = append(p.Models, &gatewayv1.Model{Id: titan, Embeds: true})
	}
	for _, m := range p.GetModels() {
		if strings.HasPrefix(m.GetId(), "claude-") {
			m.Name, m.Id = llmgateway.NameOf(m), cmp.Or(c.ModelPrefix, "global.anthropic.")+m.GetId()
		}
	}
	return p
}

// Info describes the provider with its models. The gateway routes, limits and prices by it.
func (p *Provider) Info() *gatewayv1.ProviderInfo { return p.cfg.ProviderInfo }

// Generate answers a chat request with Converse.
func (p *Provider) Generate(ctx context.Context, req *gatewayv1.GenerateRequest) (*gatewayv1.GenerateResponse, error) {
	in := p.converse(req)
	out, err := p.client.Converse(ctx, in)
	if err != nil {
		return nil, classify(err)
	}
	var blocks []types.ContentBlock
	if m, ok := out.Output.(*types.ConverseOutputMemberMessage); ok {
		blocks = m.Value.Content
	}
	return p.response(req, aws.ToString(in.ModelId), blocks, out.StopReason, out.Usage), nil
}

// Decide picks one option through a structured generate call.
func (p *Provider) Decide(ctx context.Context, req *gatewayv1.DecideRequest) (*gatewayv1.DecideResponse, error) {
	return llmgateway.DecideVia(ctx, p, req)
}

// converse builds the Converse input of a chat request.
func (p *Provider) converse(req *gatewayv1.GenerateRequest) *bedrockruntime.ConverseInput {
	spec := req.GetModel()
	id := spec.GetModel()
	anthropic := strings.Contains(id, "anthropic.")
	in := &bedrockruntime.ConverseInput{ModelId: aws.String(id), Messages: messages(req.GetMessages(), anthropic),
		InferenceConfig: inference(req)}
	if req.GetSystem() != "" {
		in.System = []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: req.GetSystem()}}
		if anthropic {
			in.System = append(in.System, &types.SystemContentBlockMemberCachePoint{
				Value: types.CachePointBlock{Type: types.CachePointTypeDefault}})
		}
	}
	if len(req.GetTools()) > 0 {
		in.ToolConfig = &types.ToolConfiguration{Tools: tools(req.GetTools())}
	}
	in.OutputConfig = outputConfig(spec, req)
	if anthropic && spec.GetThinkingBudgetTokens() > 0 {
		in.AdditionalModelRequestFields = document.NewLazyDocument(map[string]any{"thinking": map[string]any{
			"type": "enabled", "budget_tokens": spec.GetThinkingBudgetTokens()}})
	}
	return in
}

// inference carries the output cap, temperature and stop sequences.
func inference(req *gatewayv1.GenerateRequest) *types.InferenceConfiguration {
	ic := &types.InferenceConfiguration{StopSequences: req.GetStop()}
	if n := llmgateway.MaxTokens(req, 4096); n > 0 {
		ic.MaxTokens = aws.Int32(n)
	}
	if t, ok := llmgateway.Temperature(req); ok {
		ic.Temperature = aws.Float32(float32(t))
	}
	return ic
}

// outputConfig carries effort and the structured output schema.
func outputConfig(spec *commonv1.ModelSpec, req *gatewayv1.GenerateRequest) *types.OutputConfig {
	if spec.GetEffort() == "" && req.GetOutputSchema() == nil {
		return nil
	}
	oc := &types.OutputConfig{}
	if spec.GetEffort() != "" {
		oc.Effort = aws.String(spec.GetEffort())
	}
	if s := req.GetOutputSchema(); s != nil {
		raw, _ := json.Marshal(s.AsMap())
		oc.TextFormat = &types.OutputFormat{Type: types.OutputFormatTypeJsonSchema,
			Structure: &types.OutputFormatStructureMemberJsonSchema{Value: types.JsonSchemaDefinition{
				Name: aws.String("output"), Schema: aws.String(string(raw))}}}
	}
	return oc
}

// classify marks throttling, overload and timeouts as transient.
func classify(err error) error {
	var (
		throttle *types.ThrottlingException
		busy     *types.ServiceUnavailableException
		notReady *types.ModelNotReadyException
		internal *types.InternalServerException
		timeout  *types.ModelTimeoutException
	)
	if errors.As(err, &throttle) {
		return &llmgateway.Transient{Err: err, Limited: true}
	}
	if errors.As(err, &busy) || errors.As(err, &notReady) ||
		errors.As(err, &internal) || errors.As(err, &timeout) {
		return &llmgateway.Transient{Err: err}
	}
	return err
}

// Conversions between the contract's messages and Bedrock's Converse shapes.

// messages turns the conversation into Converse messages. A part marked for caching is followed by a cache point
// on Anthropic models.
func messages(in []*gatewayv1.Message, anthropic bool) []types.Message {
	out := make([]types.Message, 0, len(in))
	for _, m := range in {
		var blocks []types.ContentBlock
		for _, part := range m.GetContent() {
			b := block(part)
			if b == nil {
				continue
			}
			blocks = append(blocks, b)
			if part.GetCache() && anthropic {
				blocks = append(blocks, &types.ContentBlockMemberCachePoint{
					Value: types.CachePointBlock{Type: types.CachePointTypeDefault}})
			}
		}
		out = append(out, types.Message{Role: types.ConversationRole(m.GetRole()), Content: blocks})
	}
	return out
}

// block turns one content part into a content block.
func block(part *gatewayv1.ContentPart) types.ContentBlock {
	switch x := part.GetPart().(type) {
	case *gatewayv1.ContentPart_Text:
		return &types.ContentBlockMemberText{Value: x.Text}
	case *gatewayv1.ContentPart_ToolUse:
		input := llmgateway.StructMap(x.ToolUse.GetInput())
		if input == nil {
			input = map[string]any{}
		}
		return &types.ContentBlockMemberToolUse{Value: types.ToolUseBlock{ToolUseId: aws.String(x.ToolUse.GetId()),
			Name: aws.String(x.ToolUse.GetName()), Input: document.NewLazyDocument(input)}}
	case *gatewayv1.ContentPart_ToolResult:
		r := types.ToolResultBlock{ToolUseId: aws.String(x.ToolResult.GetToolUseId()),
			Content: []types.ToolResultContentBlock{&types.ToolResultContentBlockMemberText{
				Value: x.ToolResult.GetContent()}}}
		if x.ToolResult.GetIsError() {
			r.Status = types.ToolResultStatusError
		}
		return &types.ContentBlockMemberToolResult{Value: r}
	case *gatewayv1.ContentPart_ImagePng:
		return &types.ContentBlockMemberImage{Value: types.ImageBlock{Format: types.ImageFormatPng,
			Source: &types.ImageSourceMemberBytes{Value: x.ImagePng}}}
	}
	return nil
}

// tools turns tool definitions into tool specifications.
func tools(in []*gatewayv1.Tool) []types.Tool {
	out := make([]types.Tool, 0, len(in))
	for _, t := range in {
		schema := llmgateway.StructMap(t.GetInputSchema())
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		spec := types.ToolSpecification{Name: aws.String(t.GetName()),
			InputSchema: &types.ToolInputSchemaMemberJson{Value: document.NewLazyDocument(schema)}}
		if t.GetDescription() != "" {
			spec.Description = aws.String(t.GetDescription())
		}
		out = append(out, &types.ToolMemberToolSpec{Value: spec})
	}
	return out
}

// stopReasons maps Bedrock's stop reasons onto the contract's.
var stopReasons = map[types.StopReason]string{types.StopReasonGuardrailIntervened: "refusal",
	types.StopReasonContentFiltered: "refusal", types.StopReasonModelContextWindowExceeded: "max_tokens"}

// response builds a GenerateResponse from an answer's blocks, stop reason and usage.
func (p *Provider) response(req *gatewayv1.GenerateRequest, model string, blocks []types.ContentBlock,
	stop types.StopReason, u *types.TokenUsage) *gatewayv1.GenerateResponse {
	out := &gatewayv1.GenerateResponse{Model: model, Provider: p.cfg.GetName(), StopReason: string(stop),
		Usage: usage(u)}
	if r, ok := stopReasons[stop]; ok {
		out.StopReason = r
	}
	var text strings.Builder
	for _, b := range blocks {
		switch x := b.(type) {
		case *types.ContentBlockMemberText:
			text.WriteString(x.Value)
			out.Content = append(out.Content, llmgateway.TextPart(x.Value))
		case *types.ContentBlockMemberToolUse:
			out.Content = append(out.Content, llmgateway.ToolUsePart(aws.ToString(x.Value.ToolUseId),
				aws.ToString(x.Value.Name), docStruct(x.Value.Input)))
		}
	}
	if req.GetOutputSchema() != nil && out.StopReason == "end_turn" {
		out.Structured = llmgateway.JSONStruct([]byte(text.String()))
	}
	return out
}

// usage converts Bedrock's token counts.
func usage(u *types.TokenUsage) *gatewayv1.Usage {
	if u == nil {
		return &gatewayv1.Usage{}
	}
	return &gatewayv1.Usage{InputTokens: aws.ToInt32(u.InputTokens), OutputTokens: aws.ToInt32(u.OutputTokens),
		CacheReadTokens: aws.ToInt32(u.CacheReadInputTokens), CacheWriteTokens: aws.ToInt32(u.CacheWriteInputTokens)}
}

// docStruct turns a document into a protobuf struct.
func docStruct(d document.Interface) *structpb.Struct {
	if d == nil {
		return &structpb.Struct{}
	}
	raw, err := d.MarshalSmithyDocument()
	if err != nil {
		return &structpb.Struct{}
	}
	if s := llmgateway.JSONStruct(raw); s != nil {
		return s
	}
	return &structpb.Struct{}
}

// Embeddings on Bedrock through InvokeModel: Titan Text Embeddings v2 takes one text per call, Cohere Embed takes
// a batch and a purpose.

// Embed turns texts into vectors.
func (p *Provider) Embed(ctx context.Context, req *gatewayv1.EmbedRequest) (*gatewayv1.EmbedResponse, error) {
	model := req.GetModel().GetModel()
	out := &gatewayv1.EmbedResponse{Model: model, Provider: p.cfg.GetName(), Usage: &gatewayv1.Usage{}}
	var err error
	if strings.Contains(model, "cohere.") {
		out.Vectors, err = p.cohere(ctx, model, req)
	} else {
		out.Vectors, out.Usage.InputTokens, err = p.titan(ctx, model, req.GetTexts())
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// invoke calls a model with a JSON body and decodes its JSON answer.
func (p *Provider) invoke(ctx context.Context, model string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	resp, err := p.client.InvokeModel(ctx, &bedrockruntime.InvokeModelInput{ModelId: aws.String(model), Body: body,
		ContentType: aws.String("application/json"), Accept: aws.String("application/json")})
	if err != nil {
		return classify(err)
	}
	return json.Unmarshal(resp.Body, out)
}

// titan embeds one text per call.
func (p *Provider) titan(ctx context.Context, model string, texts []string) ([]*gatewayv1.Vector, int32, error) {
	vecs := make([]*gatewayv1.Vector, 0, len(texts))
	var tokens int32
	for _, t := range texts {
		var out struct {
			Embedding           []float32 `json:"embedding"`
			InputTextTokenCount int32     `json:"inputTextTokenCount"`
		}
		in := map[string]any{"inputText": t, "dimensions": p.cfg.EmbedDim, "normalize": true}
		if p.cfg.EmbedDim <= 0 {
			delete(in, "dimensions")
		}
		if err := p.invoke(ctx, model, in, &out); err != nil {
			return nil, 0, err
		}
		vecs = append(vecs, &gatewayv1.Vector{Values: out.Embedding})
		tokens += out.InputTextTokenCount
	}
	return vecs, tokens, nil
}

// cohere embeds a batch, as a search query or as documents.
func (p *Provider) cohere(ctx context.Context, model string, req *gatewayv1.EmbedRequest) ([]*gatewayv1.Vector, error) {
	kind := "search_document"
	if req.GetPurpose() == "query" {
		kind = "search_query"
	}
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	in := map[string]any{"texts": req.GetTexts(), "input_type": kind, "truncate": "END"}
	if err := p.invoke(ctx, model, in, &out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(req.GetTexts()) {
		return nil, fmt.Errorf("bedrock: %d vectors for %d texts", len(out.Embeddings), len(req.GetTexts()))
	}
	vecs := make([]*gatewayv1.Vector, len(out.Embeddings))
	for i, e := range out.Embeddings {
		vecs[i] = &gatewayv1.Vector{Values: e}
	}
	return vecs, nil
}

// ConverseStream: events are folded into the same answer Converse gives, with text deltas and finished tool uses
// passed on as they arrive.

// Stream answers a chat request with ConverseStream.
func (p *Provider) Stream(ctx context.Context, req *gatewayv1.GenerateRequest, emit func(
	*gatewayv1.StreamEvent) error) error {
	c := p.converse(req)
	in := &bedrockruntime.ConverseStreamInput{ModelId: c.ModelId, Messages: c.Messages, System: c.System,
		InferenceConfig: c.InferenceConfig, ToolConfig: c.ToolConfig, OutputConfig: c.OutputConfig,
		AdditionalModelRequestFields: c.AdditionalModelRequestFields}
	out, err := p.client.ConverseStream(ctx, in)
	if err != nil {
		return classify(err)
	}
	st := out.GetStream()
	defer func() { _ = st.Close() }()
	f := &folder{emit: emit, tools: map[int32]*types.ToolUseBlock{}, inputs: map[int32]string{}}
	err = f.read(st)
	resp := p.response(req, aws.ToString(c.ModelId), f.blocks, f.stop, f.usage)
	if err != nil {
		return llmgateway.Broken(req, resp.GetUsage(), f.uncounted(), err)
	}
	return emit(&gatewayv1.StreamEvent{Event: &gatewayv1.StreamEvent_Done{Done: resp}})
}

// folder builds the answer from the events of a stream.
type folder struct {
	emit   func(*gatewayv1.StreamEvent) error
	text   map[int32]int
	blocks []types.ContentBlock
	tools  map[int32]*types.ToolUseBlock
	inputs map[int32]string
	stop   types.StopReason
	usage  *types.TokenUsage
}

// read folds in every event of a stream. One that ends before messageStop was cut.
func (f *folder) read(st *bedrockruntime.ConverseStreamEventStream) error {
	for ev := range st.Events() {
		if err := f.event(ev); err != nil {
			return err
		}
	}
	if err := st.Err(); err != nil {
		return classify(err)
	}
	if f.stop == "" {
		return &llmgateway.Transient{Err: errors.New("bedrock: the stream ended before messageStop")}
	}
	return nil
}

// uncounted is the generated text that Bedrock has not counted, none once it has sent the usage.
func (f *folder) uncounted() string {
	if f.usage != nil {
		return ""
	}
	var out strings.Builder
	for _, b := range f.blocks {
		if t, ok := b.(*types.ContentBlockMemberText); ok {
			out.WriteString(t.Value)
		}
	}
	for i, t := range f.tools {
		out.WriteString(aws.ToString(t.Name) + f.inputs[i])
	}
	return out.String()
}

// event folds one event in.
func (f *folder) event(ev types.ConverseStreamOutput) error {
	switch e := ev.(type) {
	case *types.ConverseStreamOutputMemberContentBlockStart:
		if t, ok := e.Value.Start.(*types.ContentBlockStartMemberToolUse); ok {
			f.tools[aws.ToInt32(e.Value.ContentBlockIndex)] = &types.ToolUseBlock{ToolUseId: t.Value.ToolUseId,
				Name: t.Value.Name}
		}
	case *types.ConverseStreamOutputMemberContentBlockDelta:
		return f.delta(aws.ToInt32(e.Value.ContentBlockIndex), e.Value.Delta)
	case *types.ConverseStreamOutputMemberContentBlockStop:
		return f.close(aws.ToInt32(e.Value.ContentBlockIndex))
	case *types.ConverseStreamOutputMemberMessageStop:
		f.stop = e.Value.StopReason
	case *types.ConverseStreamOutputMemberMetadata:
		f.usage = e.Value.Usage
	}
	return nil
}

// delta adds to an open block and passes text on.
func (f *folder) delta(i int32, d types.ContentBlockDelta) error {
	switch x := d.(type) {
	case *types.ContentBlockDeltaMemberText:
		if f.text == nil {
			f.text = map[int32]int{}
		}
		if at, ok := f.text[i]; ok {
			b := f.blocks[at].(*types.ContentBlockMemberText)
			b.Value += x.Value
		} else {
			f.text[i] = len(f.blocks)
			f.blocks = append(f.blocks, &types.ContentBlockMemberText{Value: x.Value})
		}
		return f.emit(&gatewayv1.StreamEvent{Event: &gatewayv1.StreamEvent_TextDelta{TextDelta: x.Value}})
	case *types.ContentBlockDeltaMemberToolUse:
		f.inputs[i] += aws.ToString(x.Value.Input)
	}
	return nil
}

// close ends a block. A finished tool use is kept and passed on.
func (f *folder) close(i int32) error {
	t, ok := f.tools[i]
	if !ok {
		return nil
	}
	input := map[string]any{}
	if raw := f.inputs[i]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &input); err != nil {
			return fmt.Errorf("bedrock: unreadable tool input: %w", err)
		}
	}
	t.Input = document.NewLazyDocument(input)
	f.blocks = append(f.blocks, &types.ContentBlockMemberToolUse{Value: *t})
	use := &gatewayv1.ToolUse{Id: aws.ToString(t.ToolUseId), Name: aws.ToString(t.Name), Input: llmgateway.MapStruct(
		input)}
	return f.emit(&gatewayv1.StreamEvent{Event: &gatewayv1.StreamEvent_ToolUse{ToolUse: use}})
}
