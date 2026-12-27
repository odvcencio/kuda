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

local function refresh_lenses(bufnr)
  vim.lsp.codelens.refresh({ bufnr = bufnr })
end

-- Set vim.g.kuda_refresh_lenses = true to refresh labels on attach.
local function on_attach(client, bufnr)
  if vim.g.kuda_refresh_lenses and client.server_capabilities.codeLensProvider then
    refresh_lenses(bufnr)
  end
end

-- Neovim 0.11+ native vim.lsp.config API.
if vim.lsp and vim.lsp.config and vim.lsp.enable then
  vim.lsp.config("kuda", {
    cmd = { "kuda", "lsp" },
    filetypes = { "kuda", "kdm" },
    root_markers = root_markers,
    on_attach = on_attach,
    settings = {
      kuda = {
        inlayHints = { enable = true },
      },
    },
  })
  vim.lsp.enable("kuda")
else
  -- Neovim 0.10 can start a client directly on FileType.
  vim.api.nvim_create_autocmd("FileType", {
    group = vim.api.nvim_create_augroup("KudaLsp", { clear = true }),
    pattern = { "kuda", "kdm" },
    callback = function(event)
      local root = vim.fs.root(event.buf, root_markers)
        or vim.fs.dirname(vim.api.nvim_buf_get_name(event.buf))
      vim.lsp.start({
        name = "kuda",
        cmd = { "kuda", "lsp" },
        root_dir = root,
        cmd_cwd = root,
        on_attach = on_attach,
      }, { bufnr = event.buf })
    end,
  })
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

vim.api.nvim_create_user_command("KudaProbe", function()
  if vim.fn.executable("kuda") == 0 then
    vim.notify("Cannot find kuda on PATH", vim.log.levels.ERROR)
    return
  end
  vim.system({ "kuda", "lsp", "--probe", "--client", "neovim" }, {
    cwd = vim.fs.root(0, root_markers),
    text = true,
  }, vim.schedule_wrap(function(result)
    local level = result.code == 0 and vim.log.levels.INFO or vim.log.levels.ERROR
    vim.notify((result.stdout or "") .. (result.stderr or ""), level)
  end))
end, { desc = "Check Kuda language server capabilities" })

vim.api.nvim_create_user_command("KudaLens", function()
  refresh_lenses(vim.api.nvim_get_current_buf())
end, { desc = "Refresh Kuda CodeLens labels" })
