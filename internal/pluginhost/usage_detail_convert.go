package pluginhost

import (
	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pluginUsageDetailFromCore converts host usage counters into the plugin-facing
// contract. The v2 TokenBreakdown is host-derived accounting and is not exposed.
func pluginUsageDetailFromCore(detail coreusage.Detail) pluginapi.UsageDetail {
	return pluginapi.UsageDetail{
		InputTokens:              detail.InputTokens,
		OutputTokens:             detail.OutputTokens,
		ReasoningTokens:          detail.ReasoningTokens,
		CachedTokens:             detail.CachedTokens,
		CacheReadTokens:          detail.CacheReadTokens,
		CacheCreationTokens:      detail.CacheCreationTokens,
		TotalTokens:              detail.TotalTokens,
		ResponseServiceTier:      detail.ResponseServiceTier,
		CacheCreation5mTokens:    coreusage.CloneInt64Ptr(detail.CacheCreation5mTokens),
		CacheCreation30mTokens:   coreusage.CloneInt64Ptr(detail.CacheCreation30mTokens),
		CacheCreation1hTokens:    coreusage.CloneInt64Ptr(detail.CacheCreation1hTokens),
		CacheCreation12hTokens:   coreusage.CloneInt64Ptr(detail.CacheCreation12hTokens),
		TextInputTokens:          coreusage.CloneInt64Ptr(detail.TextInputTokens),
		ImageInputTokens:         coreusage.CloneInt64Ptr(detail.ImageInputTokens),
		AudioInputTokens:         coreusage.CloneInt64Ptr(detail.AudioInputTokens),
		VideoInputTokens:         coreusage.CloneInt64Ptr(detail.VideoInputTokens),
		FileInputTokens:          coreusage.CloneInt64Ptr(detail.FileInputTokens),
		CachedTextTokens:         coreusage.CloneInt64Ptr(detail.CachedTextTokens),
		CachedImageTokens:        coreusage.CloneInt64Ptr(detail.CachedImageTokens),
		CachedAudioTokens:        coreusage.CloneInt64Ptr(detail.CachedAudioTokens),
		TextOutputTokens:         coreusage.CloneInt64Ptr(detail.TextOutputTokens),
		ImageOutputTokens:        coreusage.CloneInt64Ptr(detail.ImageOutputTokens),
		AudioOutputTokens:        coreusage.CloneInt64Ptr(detail.AudioOutputTokens),
		AcceptedPredictionTokens: coreusage.CloneInt64Ptr(detail.AcceptedPredictionTokens),
		RejectedPredictionTokens: coreusage.CloneInt64Ptr(detail.RejectedPredictionTokens),
		CacheDetails:             pluginUsageCacheDetailsFromCore(detail.CacheDetails),
		WebSearchRequests:        coreusage.CloneInt64Ptr(detail.WebSearchRequests),
		ImageCount:               coreusage.CloneInt64Ptr(detail.ImageCount),
		RequestedImageDetails:    pluginUsageImageDetailsFromCore(detail.RequestedImageDetails),
		ImageDetails:             pluginUsageImageDetailsFromCore(detail.ImageDetails),
		MediaCounts:              pluginUsageMediaCountsFromCore(detail.MediaCounts),
		ToolUsageDetails:         pluginUsageToolDetailsFromCore(detail.ToolUsageDetails),
		Iterations:               pluginUsageIterationsFromCore(detail.Iterations),
		CostDetails:              pluginUsageCostDetailsFromCore(detail.CostDetails),
		Speed:                    detail.Speed,
		InferenceGeo:             detail.InferenceGeo,
		UpstreamServiceTier:      detail.UpstreamServiceTier,
	}
}

// coreUsageDetailFromPlugin converts plugin-reported counters into host usage
// accounting. The host derives TokenBreakdown from the converted totals.
func coreUsageDetailFromPlugin(detail pluginapi.UsageDetail) coreusage.Detail {
	return coreusage.Detail{
		InputTokens:              detail.InputTokens,
		OutputTokens:             detail.OutputTokens,
		ReasoningTokens:          detail.ReasoningTokens,
		CachedTokens:             detail.CachedTokens,
		CacheReadTokens:          detail.CacheReadTokens,
		CacheCreationTokens:      detail.CacheCreationTokens,
		TotalTokens:              detail.TotalTokens,
		ResponseServiceTier:      detail.ResponseServiceTier,
		CacheCreation5mTokens:    coreusage.CloneInt64Ptr(detail.CacheCreation5mTokens),
		CacheCreation30mTokens:   coreusage.CloneInt64Ptr(detail.CacheCreation30mTokens),
		CacheCreation1hTokens:    coreusage.CloneInt64Ptr(detail.CacheCreation1hTokens),
		CacheCreation12hTokens:   coreusage.CloneInt64Ptr(detail.CacheCreation12hTokens),
		TextInputTokens:          coreusage.CloneInt64Ptr(detail.TextInputTokens),
		ImageInputTokens:         coreusage.CloneInt64Ptr(detail.ImageInputTokens),
		AudioInputTokens:         coreusage.CloneInt64Ptr(detail.AudioInputTokens),
		VideoInputTokens:         coreusage.CloneInt64Ptr(detail.VideoInputTokens),
		FileInputTokens:          coreusage.CloneInt64Ptr(detail.FileInputTokens),
		CachedTextTokens:         coreusage.CloneInt64Ptr(detail.CachedTextTokens),
		CachedImageTokens:        coreusage.CloneInt64Ptr(detail.CachedImageTokens),
		CachedAudioTokens:        coreusage.CloneInt64Ptr(detail.CachedAudioTokens),
		TextOutputTokens:         coreusage.CloneInt64Ptr(detail.TextOutputTokens),
		ImageOutputTokens:        coreusage.CloneInt64Ptr(detail.ImageOutputTokens),
		AudioOutputTokens:        coreusage.CloneInt64Ptr(detail.AudioOutputTokens),
		AcceptedPredictionTokens: coreusage.CloneInt64Ptr(detail.AcceptedPredictionTokens),
		RejectedPredictionTokens: coreusage.CloneInt64Ptr(detail.RejectedPredictionTokens),
		CacheDetails:             coreUsageCacheDetailsFromPlugin(detail.CacheDetails),
		WebSearchRequests:        coreusage.CloneInt64Ptr(detail.WebSearchRequests),
		ImageCount:               coreusage.CloneInt64Ptr(detail.ImageCount),
		RequestedImageDetails:    coreUsageImageDetailsFromPlugin(detail.RequestedImageDetails),
		ImageDetails:             coreUsageImageDetailsFromPlugin(detail.ImageDetails),
		MediaCounts:              coreUsageMediaCountsFromPlugin(detail.MediaCounts),
		ToolUsageDetails:         coreUsageToolDetailsFromPlugin(detail.ToolUsageDetails),
		Iterations:               coreUsageIterationsFromPlugin(detail.Iterations),
		CostDetails:              coreUsageCostDetailsFromPlugin(detail.CostDetails),
		Speed:                    detail.Speed,
		InferenceGeo:             detail.InferenceGeo,
		UpstreamServiceTier:      detail.UpstreamServiceTier,
	}
}

func pluginUsageCacheDetailsFromCore(detail *coreusage.CacheDetails) *pluginapi.UsageCacheDetails {
	if detail == nil {
		return nil
	}
	out := &pluginapi.UsageCacheDetails{
		Mode:                    detail.Mode,
		TTL:                     detail.TTL,
		Retention:               detail.Retention,
		Ephemeral5mInputTokens:  coreusage.CloneInt64Ptr(detail.Ephemeral5mInputTokens),
		Ephemeral30mInputTokens: coreusage.CloneInt64Ptr(detail.Ephemeral30mInputTokens),
		Ephemeral1hInputTokens:  coreusage.CloneInt64Ptr(detail.Ephemeral1hInputTokens),
		Ephemeral12hInputTokens: coreusage.CloneInt64Ptr(detail.Ephemeral12hInputTokens),
	}
	if len(detail.ByTTL) > 0 {
		out.ByTTL = make(map[string]int64, len(detail.ByTTL))
		for key, value := range detail.ByTTL {
			out.ByTTL[key] = value
		}
	}
	return out
}

func coreUsageCacheDetailsFromPlugin(detail *pluginapi.UsageCacheDetails) *coreusage.CacheDetails {
	if detail == nil {
		return nil
	}
	out := &coreusage.CacheDetails{
		Mode:                    detail.Mode,
		TTL:                     detail.TTL,
		Retention:               detail.Retention,
		Ephemeral5mInputTokens:  coreusage.CloneInt64Ptr(detail.Ephemeral5mInputTokens),
		Ephemeral30mInputTokens: coreusage.CloneInt64Ptr(detail.Ephemeral30mInputTokens),
		Ephemeral1hInputTokens:  coreusage.CloneInt64Ptr(detail.Ephemeral1hInputTokens),
		Ephemeral12hInputTokens: coreusage.CloneInt64Ptr(detail.Ephemeral12hInputTokens),
	}
	if len(detail.ByTTL) > 0 {
		out.ByTTL = make(map[string]int64, len(detail.ByTTL))
		for key, value := range detail.ByTTL {
			out.ByTTL[key] = value
		}
	}
	return out
}

func pluginUsageToolDetailsFromCore(detail *coreusage.ToolUsageDetails) *pluginapi.UsageToolDetails {
	if detail == nil {
		return nil
	}
	out := &pluginapi.UsageToolDetails{
		WebSearchCalls:         coreusage.CloneInt64Ptr(detail.WebSearchCalls),
		WebSearchQueries:       coreusage.CloneInt64Ptr(detail.WebSearchQueries),
		WebFetchCalls:          coreusage.CloneInt64Ptr(detail.WebFetchCalls),
		NumSearchResults:       coreusage.CloneInt64Ptr(detail.NumSearchResults),
		NumSourcesUsed:         coreusage.CloneInt64Ptr(detail.NumSourcesUsed),
		NumServerSideToolsUsed: coreusage.CloneInt64Ptr(detail.NumServerSideToolsUsed),
		ToolCallsRequested:     coreusage.CloneInt64Ptr(detail.ToolCallsRequested),
		ToolCallsExecuted:      coreusage.CloneInt64Ptr(detail.ToolCallsExecuted),
		XSearchCalls:           coreusage.CloneInt64Ptr(detail.XSearchCalls),
		XPostsFetched:          coreusage.CloneInt64Ptr(detail.XPostsFetched),
		XUsersFetched:          coreusage.CloneInt64Ptr(detail.XUsersFetched),
		CodeExecutionCalls:     coreusage.CloneInt64Ptr(detail.CodeExecutionCalls),
		FileSearchCalls:        coreusage.CloneInt64Ptr(detail.FileSearchCalls),
		MCPCalls:               coreusage.CloneInt64Ptr(detail.MCPCalls),
		DocumentSearchCalls:    coreusage.CloneInt64Ptr(detail.DocumentSearchCalls),
		ImageGenerationCalls:   coreusage.CloneInt64Ptr(detail.ImageGenerationCalls),
	}
	if len(detail.Extra) > 0 {
		out.Extra = make(map[string]int64, len(detail.Extra))
		for key, value := range detail.Extra {
			out.Extra[key] = value
		}
	}
	return out
}

func coreUsageToolDetailsFromPlugin(detail *pluginapi.UsageToolDetails) *coreusage.ToolUsageDetails {
	if detail == nil {
		return nil
	}
	out := &coreusage.ToolUsageDetails{
		WebSearchCalls:         coreusage.CloneInt64Ptr(detail.WebSearchCalls),
		WebSearchQueries:       coreusage.CloneInt64Ptr(detail.WebSearchQueries),
		WebFetchCalls:          coreusage.CloneInt64Ptr(detail.WebFetchCalls),
		NumSearchResults:       coreusage.CloneInt64Ptr(detail.NumSearchResults),
		NumSourcesUsed:         coreusage.CloneInt64Ptr(detail.NumSourcesUsed),
		NumServerSideToolsUsed: coreusage.CloneInt64Ptr(detail.NumServerSideToolsUsed),
		ToolCallsRequested:     coreusage.CloneInt64Ptr(detail.ToolCallsRequested),
		ToolCallsExecuted:      coreusage.CloneInt64Ptr(detail.ToolCallsExecuted),
		XSearchCalls:           coreusage.CloneInt64Ptr(detail.XSearchCalls),
		XPostsFetched:          coreusage.CloneInt64Ptr(detail.XPostsFetched),
		XUsersFetched:          coreusage.CloneInt64Ptr(detail.XUsersFetched),
		CodeExecutionCalls:     coreusage.CloneInt64Ptr(detail.CodeExecutionCalls),
		FileSearchCalls:        coreusage.CloneInt64Ptr(detail.FileSearchCalls),
		MCPCalls:               coreusage.CloneInt64Ptr(detail.MCPCalls),
		DocumentSearchCalls:    coreusage.CloneInt64Ptr(detail.DocumentSearchCalls),
		ImageGenerationCalls:   coreusage.CloneInt64Ptr(detail.ImageGenerationCalls),
	}
	if len(detail.Extra) > 0 {
		out.Extra = make(map[string]int64, len(detail.Extra))
		for key, value := range detail.Extra {
			out.Extra[key] = value
		}
	}
	return out
}

func pluginUsageIterationsFromCore(items *[]coreusage.IterationUsage) *[]pluginapi.UsageIteration {
	if items == nil {
		return nil
	}
	out := make([]pluginapi.UsageIteration, 0, len(*items))
	for _, item := range *items {
		out = append(out, pluginapi.UsageIteration{
			Type:                     item.Type,
			Model:                    item.Model,
			InputTokens:              coreusage.CloneInt64Ptr(item.InputTokens),
			OutputTokens:             coreusage.CloneInt64Ptr(item.OutputTokens),
			ThinkingTokens:           coreusage.CloneInt64Ptr(item.ThinkingTokens),
			ReasoningTokens:          coreusage.CloneInt64Ptr(item.ReasoningTokens),
			CacheReadInputTokens:     coreusage.CloneInt64Ptr(item.CacheReadInputTokens),
			CacheCreationInputTokens: coreusage.CloneInt64Ptr(item.CacheCreationInputTokens),
			CacheCreation5mTokens:    coreusage.CloneInt64Ptr(item.CacheCreation5mTokens),
			CacheCreation1hTokens:    coreusage.CloneInt64Ptr(item.CacheCreation1hTokens),
			CacheCreation:            pluginUsageCacheDetailsFromCore(item.CacheCreation),
		})
	}
	return &out
}

func coreUsageIterationsFromPlugin(items *[]pluginapi.UsageIteration) *[]coreusage.IterationUsage {
	if items == nil {
		return nil
	}
	out := make([]coreusage.IterationUsage, 0, len(*items))
	for _, item := range *items {
		out = append(out, coreusage.IterationUsage{
			Type:                     item.Type,
			Model:                    item.Model,
			InputTokens:              coreusage.CloneInt64Ptr(item.InputTokens),
			OutputTokens:             coreusage.CloneInt64Ptr(item.OutputTokens),
			ThinkingTokens:           coreusage.CloneInt64Ptr(item.ThinkingTokens),
			ReasoningTokens:          coreusage.CloneInt64Ptr(item.ReasoningTokens),
			CacheReadInputTokens:     coreusage.CloneInt64Ptr(item.CacheReadInputTokens),
			CacheCreationInputTokens: coreusage.CloneInt64Ptr(item.CacheCreationInputTokens),
			CacheCreation5mTokens:    coreusage.CloneInt64Ptr(item.CacheCreation5mTokens),
			CacheCreation1hTokens:    coreusage.CloneInt64Ptr(item.CacheCreation1hTokens),
			CacheCreation:            coreUsageCacheDetailsFromPlugin(item.CacheCreation),
		})
	}
	return &out
}

func pluginUsageImageDetailsFromCore(detail *coreusage.ImageDetails) *pluginapi.UsageImageDetails {
	if detail == nil {
		return nil
	}
	return &pluginapi.UsageImageDetails{
		Size:           detail.Size,
		Resolution:     detail.Resolution,
		ImageSize:      detail.ImageSize,
		AspectRatio:    detail.AspectRatio,
		Quality:        detail.Quality,
		Background:     detail.Background,
		OutputFormat:   detail.OutputFormat,
		ResponseFormat: detail.ResponseFormat,
		MimeType:       detail.MimeType,
		InputFidelity:  detail.InputFidelity,
	}
}

func coreUsageImageDetailsFromPlugin(detail *pluginapi.UsageImageDetails) *coreusage.ImageDetails {
	if detail == nil {
		return nil
	}
	return &coreusage.ImageDetails{
		Size:           detail.Size,
		Resolution:     detail.Resolution,
		ImageSize:      detail.ImageSize,
		AspectRatio:    detail.AspectRatio,
		Quality:        detail.Quality,
		Background:     detail.Background,
		OutputFormat:   detail.OutputFormat,
		ResponseFormat: detail.ResponseFormat,
		MimeType:       detail.MimeType,
		InputFidelity:  detail.InputFidelity,
	}
}

func pluginUsageMediaCountsFromCore(detail *coreusage.MediaCounts) *pluginapi.UsageMediaCounts {
	if detail == nil {
		return nil
	}
	out := &pluginapi.UsageMediaCounts{
		PromptMedia:     coreusage.CloneInt64Ptr(detail.PromptMedia),
		CompletionMedia: coreusage.CloneInt64Ptr(detail.CompletionMedia),
		PromptAudio:     coreusage.CloneInt64Ptr(detail.PromptAudio),
	}
	if detail.AudioSeconds != nil {
		seconds := *detail.AudioSeconds
		out.AudioSeconds = &seconds
	}
	return out
}

func coreUsageMediaCountsFromPlugin(detail *pluginapi.UsageMediaCounts) *coreusage.MediaCounts {
	if detail == nil {
		return nil
	}
	out := &coreusage.MediaCounts{
		PromptMedia:     coreusage.CloneInt64Ptr(detail.PromptMedia),
		CompletionMedia: coreusage.CloneInt64Ptr(detail.CompletionMedia),
		PromptAudio:     coreusage.CloneInt64Ptr(detail.PromptAudio),
	}
	if detail.AudioSeconds != nil {
		seconds := *detail.AudioSeconds
		out.AudioSeconds = &seconds
	}
	return out
}

func pluginUsageCostDetailsFromCore(detail *coreusage.CostDetails) *pluginapi.UsageCostDetails {
	if detail == nil {
		return nil
	}
	out := &pluginapi.UsageCostDetails{
		CostInUSDTicks: coreusage.CloneInt64Ptr(detail.CostInUSDTicks),
	}
	if detail.Cost != nil {
		cost := *detail.Cost
		out.Cost = &cost
	}
	if detail.IsBYOK != nil {
		byok := *detail.IsBYOK
		out.IsBYOK = &byok
	}
	if detail.UpstreamInferenceCost != nil {
		cost := *detail.UpstreamInferenceCost
		out.UpstreamInferenceCost = &cost
	}
	if detail.UpstreamInferencePromptCost != nil {
		cost := *detail.UpstreamInferencePromptCost
		out.UpstreamInferencePromptCost = &cost
	}
	if detail.UpstreamInferenceCompletionsCost != nil {
		cost := *detail.UpstreamInferenceCompletionsCost
		out.UpstreamInferenceCompletionsCost = &cost
	}
	return out
}

func coreUsageCostDetailsFromPlugin(detail *pluginapi.UsageCostDetails) *coreusage.CostDetails {
	if detail == nil {
		return nil
	}
	out := &coreusage.CostDetails{
		CostInUSDTicks: coreusage.CloneInt64Ptr(detail.CostInUSDTicks),
	}
	if detail.Cost != nil {
		cost := *detail.Cost
		out.Cost = &cost
	}
	if detail.IsBYOK != nil {
		byok := *detail.IsBYOK
		out.IsBYOK = &byok
	}
	if detail.UpstreamInferenceCost != nil {
		cost := *detail.UpstreamInferenceCost
		out.UpstreamInferenceCost = &cost
	}
	if detail.UpstreamInferencePromptCost != nil {
		cost := *detail.UpstreamInferencePromptCost
		out.UpstreamInferencePromptCost = &cost
	}
	if detail.UpstreamInferenceCompletionsCost != nil {
		cost := *detail.UpstreamInferenceCompletionsCost
		out.UpstreamInferenceCompletionsCost = &cost
	}
	return out
}
