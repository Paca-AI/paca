# Architecture Diagram

## High-Level Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                         MCP Client                              │
│                    (Claude, etc.)                               │
└────────────────────────┬────────────────────────────────────────┘
                         │
                         │ stdio
                         ▼
┌─────────────────────────────────────────────────────────────────┐
│                       index.ts (Entry)                          │
│  - Load configuration (PACA_API_KEY, PACA_API_URL)             │
│  - Initialize PacaAPIClient                                     │
│  - Create MCP Server (async — loads plugin modules)            │
│  - Connect to stdio transport                                   │
└────────────────────────┬────────────────────────────────────────┘
                         │
                         ▼
┌─────────────────────────────────────────────────────────────────┐
│                        server.ts  (async)                       │
│  - Load plugins: GET /api/v1/plugins → import(remoteEntryUrl)  │
│  - Create Server instance                                       │
│  - Register ListToolsRequestSchema handler                     │
│  - Register CallToolRequestSchema handler                      │
└──────────┬──────────────────────────┬───────────────────────────┘
           │                          │
           │ core tools               │ plugin tools
           ▼                          ▼
┌──────────────────────┐   ┌──────────────────────────────────────┐
│  tools/index.ts      │   │  plugin-loader.ts (PluginRegistry)   │
│  getAllTools()        │   │  - getAllTools() → plugin tool defs  │
│  handleToolCall()    │   │  - handleToolCall() → dispatch to    │
└──────┬───────┬───────┘   │    plugin entry.handleToolCall()     │
       │       │           └──────────────────┬───────────────────┘
       │       │                              │
       ▼       ▼                              ▼ HTTP + X-API-Key
  [core tool handlers]           /api/v1/plugins/{pluginId}/…
       │
       ▼
  api/client.ts (PacaAPIClient)
       │
       │ HTTP + X-API-Key
       ▼
  Paca API (/api/v1/…)
```

## Layer Responsibilities

### Entry Layer (`index.ts`)
- **Purpose**: Application bootstrap
- **Responsibilities**:
  - Let `cli/route.ts` decide what the arguments start: the MCP server or a command. MCP clients run the bare binary, so without arguments it is the server unless stdin is a terminal
  - Import only the code of what it starts, so a command does not wait for the server's modules
  - Load environment variables
  - Validate configuration
  - Initialize server (awaits plugin loading)
  - Handle startup errors

### Command Line (`cli/`)
- **Purpose**: `paca <command>` for people and scripts, on the same API clients as the MCP tools
- **Responsibilities**:
  - `main.ts` finds the command, `command.ts` parses its flags with `node:util` `parseArgs`, `help.ts` prints the help from the same definitions, `errors.ts` turns an error into a message and an exit code
  - `session.ts` picks the server and its API key as a pair from one source (the environment or `config.ts`); the MCP server never reads the config file
  - `commands/*.ts` hold parsing and printing only. Requests belong in `api/` and finding things by name in `resolve/`, where MCP tools can use them too. `__tests__/cli/imports.test.ts` fails if a command statically imports a tool, the MCP SDK or the BlockNote converter, which would make every command slow to start
- `pull.ts` and `push.ts` are older and have their own entry, `cli/index.ts`

### Server Layer (`server.ts`)
- **Purpose**: MCP protocol implementation
- **Responsibilities**:
  - Call `loadPlugins()` to fetch and import plugin MCP modules
  - Create MCP Server instance
  - Register request handlers that merge core + plugin tools
  - Connect to transport

### HTTP Layer (`http/server.ts`, experimental)
- **Purpose**: The remote mode, `paca serve-http`: MCP over Streamable HTTP (the SDK's `StreamableHTTPServerTransport` on `node:http`). Off by default and unreleased ([#906](https://github.com/Paca-AI/paca/issues/906))
- **Responsibilities**:
  - Check `Origin`, then take the caller's Paca API key from `Authorization: Bearer` (never the query string) and check it with `GET /api/v1/users/me` before a session opens
  - Build one `createServer({ apiKey, remote: true })` per session, so each caller's API calls carry their own key and local-only tools (`tools/remote-safety.ts`) are hidden and refused; plugins are not loaded in this mode, since their code runs in-process
  - Bind each session to a SHA-256 of its key, expire idle sessions, cap sessions per key, end a session on `DELETE`
  - Health check, a request ID and latency log line per request (never a credential), graceful shutdown

### Plugin Loader (`plugin-loader.ts`)
- **Purpose**: Dynamic plugin MCP module loading
- **Responsibilities**:
  - Fetch enabled plugins from `GET /api/v1/plugins`
  - Filter plugins that declare `manifest.mcp.remoteEntryUrl`
  - Dynamically `import()` each plugin's MCP entry module
  - Validate the default export against the `PluginMCPEntry` contract
  - Build a `PluginRegistry` that owns tool dispatch

### Tools Layer (`tools/`)
- **Purpose**: Core business logic and tool definitions
- **Responsibilities**:
  - Define core tool schemas
  - Implement core tool handlers
  - Route core tool calls
  - Format responses

### API Layer (`api/`)
- **Purpose**: HTTP communication
- **Responsibilities**:
  - Make HTTP requests
  - Handle authentication
  - Convert formats
  - Return typed responses

### Utils Layer (`utils/`)
- **Purpose**: Reusable utilities
- **Responsibilities**:
  - Format conversion (BlockNote ↔ Markdown)
  - Output formatting
  - Helper functions

### Types Layer (`types/`)
- **Purpose**: Type definitions
- **Responsibilities**:
  - Define interfaces
  - Define input/output types
  - Shared across modules

## Data Flow

### Startup: Plugin Loading

```
1. index.ts calls createServer(config)  [async]
   ↓
2. server.ts calls loadPlugins(config)
   ↓
3. plugin-loader.ts fetches GET /api/v1/plugins
   ↓
4. For each plugin with mcp.remoteEntryUrl:
     import(remoteEntryUrl)  →  validate PluginMCPEntry  →  register
   ↓
5. PluginRegistry built (tool name → plugin mapping)
   ↓
6. Server instance created with merged tool list
```

### Tool Call Flow

```
1. MCP Client sends tool call
   ↓
2. stdio transport receives message
   ↓
3. server.ts routes to CallToolRequestSchema handler
   ↓
4. Try PluginRegistry.handleToolCall(name, args, config)
     → if plugin owns tool: dispatch to plugin entry module
     → plugin calls /api/v1/plugins/{pluginId}/…
   ↓ (if not a plugin tool)
5. tools/index.ts routes to domain handler
   ↓
5. Domain handler calls API client
   ↓
6. API client makes HTTP request
   ↓
7. API client receives response
   ↓
8. API client converts format (if needed)
   ↓
9. Domain handler formats output
   ↓
10. tools/index.ts returns response
   ↓
11. server.ts sends response
   ↓
12. stdio transport sends to MCP Client
```

### Format Conversion Flow

#### Reading Data (BlockNote → Markdown)

```
API Response (BlockNote JSON)
    ↓
api/client.ts receives
    ↓
utils/converters.ts.blocknoteToMarkdown()
    ↓
utils/formatters.ts.format*()
    ↓
Markdown text returned to MCP Client
```

#### Writing Data (Markdown → BlockNote)

```
MCP Client sends Markdown
    ↓
tools handler receives
    ↓
utils/converters.ts.markdownToBlocknote()
    ↓
api/client.ts sends BlockNote JSON
    ↓
API stores BlockNote JSON
```

## Module Dependencies

```
index.ts
  ├── cli/route.ts
  ├── cli/main.ts (loaded on demand)
  │     └── cli/commands/*.ts
  │           ├── cli/session.ts, cli/output.ts, …
  │           └── api/client.ts
  └── server.ts (loaded on demand)
        └── tools/index.ts
              ├── tools/project-tools.ts
              ├── tools/task-tools.ts
              ├── tools/sprint-tools.ts
              ├── tools/document-tools.ts
              ├── api/client.ts
              └── utils/index.ts
                    ├── utils/converters.ts
                    └── utils/formatters.ts

api/client.ts
  └── types/index.ts

tools/*.ts
  ├── types/index.ts
  └── utils/index.ts

utils/*.ts
  └── types/index.ts

types/index.ts
  (no dependencies)
```

## Key Design Principles

1. **Single Responsibility**: Each module has one clear purpose
2. **Dependency Inversion**: Higher layers depend on abstractions
3. **Open/Closed**: Easy to extend, closed to modification
4. **Type Safety**: Full TypeScript coverage
5. **Separation of Concerns**: Clear boundaries between layers
6. **Testability**: Each module can be tested independently

## Extension Points

### Adding a New Domain

1. Define types in `types/index.ts`
2. Add API methods to `api/client.ts`
3. Create `tools/new-domain-tools.ts`
4. Update `tools/index.ts` to register new tools
5. Add formatters to `utils/formatters.ts` (if needed)

### Adding a New Tool to Existing Domain

1. Add tool definition to `tools/[domain]-tools.ts`
2. Add handler to existing switch statement
3. Add API method to `api/client.ts` (if needed)
4. Update routing in `tools/index.ts` (if new prefix)

### Changing Format Conversion

1. Modify `utils/converters.ts`
2. No changes needed in other layers (encapsulation)

### Changing Output Format

1. Modify formatters in `utils/formatters.ts`
2. No changes needed in business logic (separation of concerns)
