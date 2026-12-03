local function escape_html(s)
  s = string.gsub(s, "&", "&amp;")
  s = string.gsub(s, "<", "&lt;")
  s = string.gsub(s, ">", "&gt;")
  s = string.gsub(s, '"', "&quot;")
  return s
end

return {
  hooks = {
    ["content:after_render"] = function(html)
      local banner = settings.get("banner_text")
      if banner == nil or banner == "" then
        banner = "Gostou deste conteúdo? Compartilhe ou assine nosso feed RSS."
      end
      return html .. '<aside class="gcg-callout"><p>' .. escape_html(banner) .. '</p></aside>'
    end,

    ["admin:menu_register"] = function()
      return { label = "Callout Editorial" }
    end,

    ["admin:page_register"] = function()
      local current = settings.get("banner_text") or ""
      return {
        title = "Reading Callout Banner",
        html = "<p>Configure a chave <code>banner_text</code> abaixo para personalizar o aviso exibido ao final dos artigos.</p><p>Valor atual: <strong>" .. escape_html(current) .. "</strong></p>"
      }
    end
  }
}
