-- Kuda (.kd) and Kuda Markup (.kdm) filetype detection and LSP 3.17 setup for Neovim 0.11+ (with 0.10 fallback).
-- Place in ~/.config/nvim/plugin/kuda.lua or require from your init.lua.

vim.filetype.add({
  extension = {
    kd = "kuda",
    kdm = "kdm",
  },
  filename = {
    ["kuda.toml"] = "toml",
  },
})

local root_markers = { "kuda.toml", ".git" }

-- Neovim 0.11+ native vim.lsp.config API.
if vim.lsp and vim.lsp.config and vim.lsp.enable then
  vim.lsp.config("kuda", {
    cmd = { "kuda", "lsp" },
    filetypes = { "kuda", "kdm" },
    root_markers = root_markers,
    settings = {
      kuda = {
        inlayHints = { enable = true },
      },
    },
  })
  vim.lsp.enable("kuda")
else
  -- Neovim 0.10 / nvim-lspconfig fallback.
  local ok_lsp, lspconfig = pcall(require, "lspconfig")
  local ok_cfg, configs = pcall(require, "lspconfig.configs")
  if ok_lsp and ok_cfg then
    if not configs.kuda then
      local util = require("lspconfig.util")
      configs.kuda = {
        default_config = {
          cmd = { "kuda", "lsp" },
          filetypes = { "kuda", "kdm" },
          root_dir = util.root_pattern(unpack(root_markers)),
          single_file_support = true,
        },
      }
    end
    lspconfig.kuda.setup({})
  end
end

-- Helper command: `:KudaAcid` calls Kuda's Plan 9 `acid/inspect` endpoint at cursor.
vim.api.nvim_create_user_command("KudaAcid", function()
  local params = {
    uri = vim.uri_from_bufnr(0),
    line = vim.api.nvim_win_get_cursor(0)[1],
  }
  vim.lsp.buf_request(0, "acid/inspect", params, function(err, result)
    if err then
      vim.notify("acid/inspect error: " .. tostring(err.message), vim.log.levels.ERROR)
      return
    end
    if result and result.acidSummary then
      vim.notify(result.acidSummary, vim.log.levels.INFO)
    end
  end)
end, { desc = "Inspect enclosing Kuda declaration via Plan 9 acid/inspect" })
