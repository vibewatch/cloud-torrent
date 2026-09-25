const svgTags = new Set(['svg', 'path', 'circle', 'rect', 'line', 'polyline']);

export function element(tag, attributes = {}, ...children) {
  const node = svgTags.has(tag) ?
    document.createElementNS('http://www.w3.org/2000/svg', tag) : document.createElement(tag);
  for (const [key, value] of Object.entries(attributes)) {
    if (value !== false && value != null) node.setAttribute(key, value === true ? '' : value);
  }
  if (attributes.class === 'row-meta') children = children.map(child => typeof child === 'string' ? element('span', {}, child) : child);
  node.append(...children.filter(child => child != null));
  return node;
}

// Preserve focused controls and open disclosures when refreshing keyed rows.
export function reconcile(parent, fresh) {
  const incomingKeys = new Set([...fresh.children].map(child => child.getAttribute('data-key')).filter(Boolean));
  for (const child of [...parent.children]) {
    const key = child.getAttribute('data-key');
    if (key && !incomingKeys.has(key)) child.remove();
  }
  let cursor = parent.firstChild;
  let keyed;
  for (const incoming of [...fresh.childNodes]) {
    let current = cursor;
    const key = incoming.nodeType === 1 && incoming.getAttribute('data-key');
    if (key) {
      keyed ??= new Map([...parent.children].filter(child => child.hasAttribute('data-key')).map(child => [child.getAttribute('data-key'), child]));
      current = keyed.get(key);
    }
    if (!current || current.nodeType !== incoming.nodeType || current.nodeName !== incoming.nodeName ||
      current.namespaceURI !== incoming.namespaceURI ||
      (!key && current.nodeType === 1 && current.hasAttribute('data-key'))) {
      parent.insertBefore(incoming, cursor); cursor = incoming.nextSibling; continue;
    }
    if (current !== cursor) parent.insertBefore(current, cursor);
    if (incoming.nodeType === 3) {
      if (current.nodeValue !== incoming.nodeValue) current.nodeValue = incoming.nodeValue;
    } else {
      for (const attr of [...current.attributes]) if (!incoming.hasAttribute(attr.name) && attr.name !== 'open') current.removeAttribute(attr.name);
      for (const attr of [...incoming.attributes]) if (current.getAttribute(attr.name) !== attr.value) current.setAttribute(attr.name, attr.value);
      reconcile(current, incoming);
    }
    cursor = current.nextSibling;
  }
  while (cursor) { const next = cursor.nextSibling; cursor.remove(); cursor = next; }
}
