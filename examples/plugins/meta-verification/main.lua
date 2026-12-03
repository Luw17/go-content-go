local function escape_attr(s)
  s = string.gsub(s, "&", "&amp;")
  s = string.gsub(s, '"', "&quot;")
  s = string.gsub(s, "<", "")
  s = string.gsub(s, ">", "")
  return s
end

return {
  hooks = {
    ["head:inject_tags"] = function(current, ctx)
      local out = current or ""
      local google = settings.get("google_verification")
      if google ~= nil and google ~= "" then
        out = out .. '<meta name="google-site-verification" content="' .. escape_attr(google) .. '">'
      end
      local bing = settings.get("bing_verification")
      if bing ~= nil and bing ~= "" then
        out = out .. '<meta name="msvalidate.01" content="' .. escape_attr(bing) .. '">'
      end
      return out
    end,

    ["admin:menu_register"] = function()
      return { label = "Verificação SEO" }
    end,

    ["admin:page_register"] = function()
      return {
        title = "Verificação de Propriedade (Google / Bing)",
        html = "<p>Informe <code>google_verification</code> e/ou <code>bing_verification</code> nas configurações do plugin para injetar automaticamente as meta tags de verificação no <code>&lt;head&gt;</code>.</p>"
      }
    end
  }
}
