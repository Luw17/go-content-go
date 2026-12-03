local function escape_json(s)
  s = string.gsub(s, "\\", "\\\\")
  s = string.gsub(s, '"', '\\"')
  s = string.gsub(s, "\n", "\\n")
  s = string.gsub(s, "\r", "")
  return s
end

return {
  hooks = {
    ["head:inject_jsonld"] = function(current, ctx)
      local name = settings.get("org_name")
      local url = settings.get("org_url")
      if name == nil or name == "" or url == nil or url == "" then
        return current
      end
      local logo = settings.get("org_logo") or ""
      if logo ~= "" then
        return '{"@context":"https://schema.org","@type":"Organization","name":"' .. escape_json(name) .. '","url":"' .. escape_json(url) .. '","logo":"' .. escape_json(logo) .. '"}'
      end
      return '{"@context":"https://schema.org","@type":"Organization","name":"' .. escape_json(name) .. '","url":"' .. escape_json(url) .. '"}'
    end,

    ["admin:menu_register"] = function()
      return { label = "Organization JSON-LD" }
    end,

    ["admin:page_register"] = function()
      return {
        title = "SEO Organization JSON-LD",
        html = "<p>Defina <code>org_name</code>, <code>org_url</code> e opcionalmente <code>org_logo</code> nas configurações abaixo para injetar dados estruturados <code>schema.org/Organization</code> no <code>&lt;head&gt;</code>.</p>"
      }
    end
  }
}
