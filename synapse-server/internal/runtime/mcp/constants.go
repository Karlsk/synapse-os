package mcp

const (
	// ServerProtocolVersion is the MCP protocol version spoken by Synapse-OS's built-in /mcp endpoint.
	ServerProtocolVersion = "2024-11-05"
	// ClientProtocolVersion is the MCP protocol version spoken by the external McpClient discovery probe.
	ClientProtocolVersion = "2025-06-18"
	// ClientMaxPages bounds paginated tools/list loops against external MCP servers.
	ClientMaxPages = 20
)

// Built-in MCP tool allowlists matching Java McpGrants.java:62-119 verbatim.
var (
	InboxTools = []string{
		"mcp__superagent__inbox_search",
		"mcp__superagent__inbox_add_todo",
		"mcp__superagent__inbox_notify",
		"mcp__superagent__inbox_mark",
		"mcp__superagent__todo_list",
		"mcp__superagent__todo_update",
	}

	FolderTools = []string{
		"mcp__superagent__file_find",
		"mcp__superagent__file_folders",
		"mcp__superagent__file_move",
		"mcp__superagent__file_create_folder",
		"mcp__superagent__file_rename_folder",
		"mcp__superagent__file_move_folder",
		"mcp__superagent__file_delete_folder",
	}

	FileTools = append([]string{
		"mcp__superagent__file_write",
		"mcp__superagent__file_save",
		"mcp__superagent__file_list",
		"mcp__superagent__file_get",
	}, FolderTools...)

	SuperFileTools = append(append([]string(nil), FolderTools...),
		"mcp__superagent__file_read",
		"mcp__superagent__file_rename",
		"mcp__superagent__file_set_tags",
		"mcp__superagent__file_delete",
	)

	SkillTools = []string{
		"mcp__superagent__skill_list",
		"mcp__superagent__skill_get",
		"mcp__superagent__skill_create",
		"mcp__superagent__skill_update",
		"mcp__superagent__skill_add_image",
	}

	SkillChatTools = []string{
		"mcp__superagent__skill_delete",
	}

	DocTools = []string{
		"mcp__superagent__feishu_doc_search",
		"mcp__superagent__feishu_doc_list",
		"mcp__superagent__feishu_doc_read",
		"mcp__superagent__feishu_doc_create",
		"mcp__superagent__feishu_doc_append",
		"mcp__superagent__feishu_doc_replace",
		"mcp__superagent__dingtalk_doc_spaces",
		"mcp__superagent__dingtalk_doc_list",
		"mcp__superagent__dingtalk_doc_read",
		"mcp__superagent__dingtalk_doc_create",
		"mcp__superagent__dingtalk_doc_replace",
		"mcp__superagent__read_link",
	}

	DocReadTools = []string{
		"mcp__superagent__feishu_doc_search",
		"mcp__superagent__feishu_doc_list",
		"mcp__superagent__feishu_doc_read",
		"mcp__superagent__dingtalk_doc_spaces",
		"mcp__superagent__dingtalk_doc_list",
		"mcp__superagent__dingtalk_doc_read",
		"mcp__superagent__read_link",
	}

	HistoryTools = []string{
		"mcp__superagent__chat_history_search",
		"mcp__superagent__chat_history_read",
	}

	WorkTools = concatSlices(FileTools, SkillTools, DocTools, HistoryTools)
)

// FilesHint instructs chat and task agents to deliver artifacts via built-in MCP
// file tools rather than only replying inline (verbatim McpGrants.java:125-132).
const FilesHint = "【交付规则】用户要的成果是一份东西（文章、讲义、报告、方案、文案、代码文件、图片、视频、PPT 等）时，" +
	"必须用 mcp__superagent__file_write（文本内容）或 mcp__superagent__file_save（工作区里生成的文件）交付，" +
	"用户会在「文件」里看到它，对话里也会出现文件卡片。不要用内置的 Write 工具写成交付物，也不要只把全文贴在回复里——那样用户拿不到文件。" +
	"修改之前交付过的文件：先用 file_list 找到它，再带 replace_id 覆盖，不要另存一份。交付后回复里简要说明内容并提文件名，不要贴路径。" +
	"交付时带上 tags（1~3 个内容主题标签，优先复用 file_list 里已在用的标签），方便用户按主题找文件。" +
	"用户说了放哪个目录就带上 folder（file_list 会列出已有目录）；没说就不填，系统会自动归档。" +
	"任务说明里给了文件 id 时，用 file_get 把它取到工作区再处理。用户要整理文件时，用 file_find 查找他能看到的文件，用 file_move 和 file_folders、file_create_folder 等目录工具操作；只有他明确要求才新建或删除目录。" +
	"只是闲聊、回答问题、给简短建议时直接回复即可，不必建文件。"

func concatSlices(parts ...[]string) []string {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]string, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
