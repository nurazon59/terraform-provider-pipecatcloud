package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithConfigure   = (*secretSetResource)(nil)
	_ resource.ResourceWithImportState = (*secretSetResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*secretSetResource)(nil)

	secretKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type secretSetResource struct {
	api        *apiClient
	openSource func(context.Context) (*gcpSecretReader, error)
}

type secretSetState struct {
	Name                 types.String `tfsdk:"name"`
	Region               types.String `tfsdk:"region"`
	SourceVersions       types.Map    `tfsdk:"source_versions"`
	EnvironmentVariables types.Map    `tfsdk:"environment_variables"`
	Revision             types.String `tfsdk:"revision"`
	KeyNames             types.Set    `tfsdk:"key_names"`
	Status               types.String `tfsdk:"status"`
}

func (r *secretSetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_set"
}

func (r *secretSetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	immutable := schema.StringAttribute{
		Required:      true,
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"name":   immutable,
		"region": immutable,
		"source_versions": schema.MapAttribute{
			Optional:    true,
			ElementType: types.StringType,
			Description: "Environment variable names mapped to fully qualified Google Secret Manager numeric version references.",
		},
		"environment_variables": schema.MapAttribute{
			Optional:    true,
			ElementType: types.StringType,
			Description: "Remote environment variable names mapped to variables read from the provider process at apply time.",
		},
		"revision": schema.StringAttribute{
			Optional:    true,
			Description: "Change this non-sensitive label to resync the set. Required with environment_variables.",
		},
		"key_names": schema.SetAttribute{Computed: true, ElementType: types.StringType},
		"status":    schema.StringAttribute{Computed: true},
	}}
}

func (r *secretSetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(cloudClients)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider configuration", "The Pipecat Cloud API client could not be configured.")
		return
	}
	r.api = clients.api
}

func (r *secretSetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	region, name, ok := strings.Cut(req.ID, "/")
	if !ok || region == "" || name == "" || strings.Contains(name, "/") {
		resp.Diagnostics.AddError("Invalid Secret Set import ID", "Use region/name as the import ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("region"), region)...)
}

func (r *secretSetResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan secretSetState
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.SourceVersions.IsUnknown() || plan.EnvironmentVariables.IsUnknown() {
		return
	}
	source, attribute, err := plan.sources()
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root(attribute), "Invalid Secret Set source", err.Error())
		return
	}
	pattern := secretVersionPattern
	if attribute == "environment_variables" {
		pattern = secretKeyPattern
	}
	keys := make([]string, 0, len(source.Elements()))
	for key, value := range source.Elements() {
		ref := value.(types.String)
		if !secretKeyPattern.MatchString(key) || (!ref.IsUnknown() && !pattern.MatchString(ref.ValueString())) {
			resp.Diagnostics.AddAttributeError(path.Root(attribute).AtMapKey(key), "Invalid secret source", "Use an environment variable name or an explicit numeric Secret Manager version for the selected source.")
			continue
		}
		keys = append(keys, key)
	}
	if !resp.Diagnostics.HasError() {
		keyNames, diags := types.SetValueFrom(ctx, types.StringType, keys)
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("key_names"), keyNames)...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), "ready")...)
	}
}

func (s secretSetState) sources() (types.Map, string, error) {
	if s.SourceVersions.IsNull() == s.EnvironmentVariables.IsNull() {
		return types.Map{}, "source_versions", errors.New("configure exactly one of source_versions and environment_variables")
	}
	if !s.EnvironmentVariables.IsNull() {
		if !s.Revision.IsUnknown() && strings.TrimSpace(s.Revision.ValueString()) == "" {
			return types.Map{}, "revision", errors.New("set a nonempty revision when reading environment variables")
		}
		if len(s.EnvironmentVariables.Elements()) == 0 {
			return types.Map{}, "environment_variables", errors.New("configure at least one environment variable")
		}
		return s.EnvironmentVariables, "environment_variables", nil
	}
	if len(s.SourceVersions.Elements()) == 0 {
		return types.Map{}, "source_versions", errors.New("configure at least one Secret Manager version reference")
	}
	return s.SourceVersions, "source_versions", nil
}

func (r *secretSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state secretSetState
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.api == nil {
		resp.Diagnostics.AddError("Pipecat Cloud API key required", "Set PCC_API_KEY to read Secret Set metadata.")
		return
	}
	set, err := r.api.readSecretSet(ctx, state.Name.ValueString())
	if errors.Is(err, errSecretSetNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err == nil {
		err = set.validate(state.Region.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read Pipecat Cloud Secret Set", err.Error())
		return
	}
	keys, diags := types.SetValueFrom(ctx, types.StringType, set.keys())
	resp.Diagnostics.Append(diags...)
	state.KeyNames = keys
	state.Status = types.StringValue(set.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *secretSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan secretSetState
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.sync(ctx, plan, true); err != nil {
		resp.Diagnostics.AddError("Could not create Pipecat Cloud Secret Set", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan secretSetState
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.sync(ctx, plan, false); err != nil {
		resp.Diagnostics.AddError("Could not sync Pipecat Cloud Secret Set", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state secretSetState
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.api == nil {
		resp.Diagnostics.AddError("Pipecat Cloud API key required", "Set PCC_API_KEY to delete a Secret Set.")
		return
	}
	name := state.Name.ValueString()
	set, err := r.api.readSecretSet(ctx, name)
	if err == nil {
		err = set.validate(state.Region.ValueString())
		if err == nil {
			err = r.api.secretSetRequest(ctx, http.MethodDelete, url.PathEscape(name), nil, nil)
		}
	}
	if err != nil && !errors.Is(err, errSecretSetNotFound) {
		resp.Diagnostics.AddError("Could not delete Pipecat Cloud Secret Set", err.Error())
	}
}

func (r *secretSetResource) sync(ctx context.Context, plan secretSetState, create bool) error {
	if r.api == nil {
		return errors.New("set PCC_API_KEY to write to Pipecat Cloud")
	}
	name, region := plan.Name.ValueString(), plan.Region.ValueString()
	set, err := r.api.readSecretSet(ctx, name)
	if create {
		if err == nil {
			return errors.New("the Secret Set already exists; import it before making changes")
		}
		if !errors.Is(err, errSecretSetNotFound) {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		if err := set.validate(region); err != nil {
			return err
		}
	}

	sourceMap, attribute, err := plan.sources()
	if err != nil {
		return err
	}
	var refs map[string]string
	if diags := sourceMap.ElementsAs(ctx, &refs, false); diags.HasError() {
		return errors.New("all Secret Set source references must be known before sync")
	}
	read := readEnvironmentSecret
	if attribute == "source_versions" {
		source, err := r.openSource(ctx)
		if err != nil {
			return err
		}
		read = source.access
	}
	return r.syncValues(ctx, name, region, refs, read)
}

func readEnvironmentSecret(_ context.Context, variable string) (string, error) {
	value, ok := os.LookupEnv(variable)
	if !ok {
		return "", fmt.Errorf("environment variable %s is not set", variable)
	}
	return environmentValue([]byte(value))
}

func (r *secretSetResource) syncValues(ctx context.Context, name, region string, refs map[string]string, read func(context.Context, string) (string, error)) error {
	keys := make([]string, 0, len(refs))
	for key := range refs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	values := make([]secretValue, 0, len(keys))
	for _, key := range keys {
		value, err := read(ctx, refs[key])
		if err != nil {
			return fmt.Errorf("could not read the secret source for %s: %w", key, err)
		}
		values = append(values, secretValue{Key: key, Value: value})
	}
	if err := r.api.putSecretSet(ctx, name, region, values); err != nil {
		return err
	}
	set, err := r.api.waitForSecretSet(ctx, name, keys, "")
	if err != nil {
		return err
	}
	if err := set.validate(region); err != nil {
		return err
	}
	for _, key := range set.keys() {
		if _, keep := refs[key]; keep {
			continue
		}
		if err := r.api.deleteSecretSetKey(ctx, name, key); err != nil {
			return err
		}
		if _, err := r.api.waitForSecretSet(ctx, name, keys, key); err != nil {
			return err
		}
	}
	return nil
}

func (s secretSetDetails) validate(region string) error {
	if s.Region != region || s.Source == "referenced" {
		return errors.New("the Secret Set must be managed by Pipecat Cloud and in the configured region")
	}
	return nil
}

func (s secretSetDetails) keys() []string {
	keys := make([]string, 0, len(s.Secrets))
	for _, secret := range s.Secrets {
		keys = append(keys, secret.FieldName)
	}
	return keys
}
