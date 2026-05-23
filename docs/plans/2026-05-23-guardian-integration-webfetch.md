# Guardian Integration for webfetch Tool

## Status
Completed.

## Overview
Add guardian policy enforcement to the `webfetch` tool so that fetching content from URLs is subject to the guardian's allow/ask/block decisions. The `webfetch` tool makes HTTP requests — this is a `GuardianActionNetwork` action.

## Context
- **Tool file**: `webfetch.go`
- **Test file**: `webfetch_test.go`
- **Reference pattern**: `weave-bash` extension (`bash.go` lines 68-317)
- **Guardian action**: `sdk.GuardianActionNetwork`
- The webfetch tool has **no sandbox integration**; guardian is the primary enforcement mechanism.
- Network access is a distinct action category from file reads and command execution.

## Development Approach
- **Testing approach**: Regular (code first, then tests)
- Complete each task fully before moving to the next
- Make small, focused changes
- **CRITICAL: every task MUST include new/updated tests**
- **CRITICAL: all tests must pass before starting next task**
- Run tests after each change

## Testing Strategy
- **Unit tests**: mock guardian with allow/block/ask/error decisions
- Verify guardian check runs before HTTP request
- Verify guardian block returns error result without making request
- Verify guardian allow proceeds to fetch logic

## Implementation Steps

### Task 1: Add guardian infrastructure to webfetch.go
- [x] Add `guardianMu sync.RWMutex`, `guardian sdk.Guardian` package-level variables
- [x] Add `setGuardian()` / `getGuardian()` helpers
- [x] Add `GuardianRegisteredTopic` listener in `init()` alongside tool registration
- [x] Add `newRequestID()` helper
- [x] Add `guardianRequest(url string) sdk.GuardianRequest` helper with `Action: sdk.GuardianActionNetwork`
- [x] Add `checkGuardian()` helper (same pattern as bash)
- [x] Add `formatGuardianBlock()` helper (same as bash)
- [x] Call `checkGuardian()` at start of `Execute()`, before URL validation and fetch
- [x] Run webfetch tests — must pass before next task

### Task 2: Add guardian tests to webfetch_test.go
- [x] Write `TestExecuteWithGuardian` with subtests:
  - "allow decision permits fetch"
  - "block decision returns guardian error"
  - "missing guardian permits fetch"
  - "guardian error returns tool error"
- [x] Add `testGuardian` mock helper
- [x] Run webfetch tests — must pass

### Task 3: Verify and cleanup
- [x] Run `make lint` in webfetch extension directory
- [x] Run full test suite for webfetch extension
- [x] Verify no regressions in existing webfetch functionality

## Technical Details

### guardianRequest for webfetch
```go
func guardianRequest(rawURL string) sdk.GuardianRequest {
    return sdk.GuardianRequest{
        ID:          newRequestID(),
        ToolName:    "webfetch",
        Action:      sdk.GuardianActionNetwork,
        Description: "Fetch URL: " + rawURL,
        Metadata: map[string]any{
            "operation": "fetch",
            "url":       rawURL,
        },
    }
}
```

### Execute ordering
1. Validate `url` parameter
2. **Guardian check** (`checkGuardian`) — if blocked, return error
3. Validate URL format (scheme, host, etc.)
4. Make HTTP request, process response

## Post-Completion
- [ ] Manual verification: test webfetch with `ask` profile — should prompt for approval
- [ ] Test with `auto` profile — should allow normal fetches, ask for unusual URLs
