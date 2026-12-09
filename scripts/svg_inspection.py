"""Conservative inspection of a small static SVG subset, never classification."""

import re
import xml.etree.ElementTree as ET

MAX_SVG_BYTES = 64 * 1024
MAX_NODES = 128
MAX_DEPTH = 12
MAX_VALUE = 2048
SVG_NS = 'http://www.w3.org/2000/svg'
NUMBER = r'[+-]?(?:[0-9]{1,5}(?:\.[0-9]{1,4})?|\.[0-9]{1,4})'
NUMBER_RE = re.compile(NUMBER)
PATH_TOKEN = re.compile(r'[MmLlHhVvZz]|' + NUMBER)
SVG_START = re.compile(rb'<(?:[A-Za-z_][A-Za-z0-9_.-]*:)?svg(?:\s|/?>)', re.I)
COLOR = re.compile(r'#[0-9a-fA-F]{3}(?:[0-9a-fA-F]{3})?')


def looks_like_svg(data):
    start = data.removeprefix(b'\xef\xbb\xbf').lstrip()
    return start.startswith(b'<') and bool(SVG_START.search(start))


def number(value, positive=False):
    if not NUMBER_RE.fullmatch(value):
        return False
    try:
        parsed = float(value)
    except (ValueError, OverflowError):
        return False
    return -10000 <= parsed <= 10000 and (not positive or parsed > 0)


def viewbox(value):
    parts = re.split(r'[\s,]+', value.strip())
    return len(parts) == 4 and all(number(v) for v in parts) and number(parts[2], True) and number(parts[3], True)


def inside(x, y, bounds):
    left, top, width, height = bounds
    return left <= x <= left + width and top <= y <= top + height


def path_data(value, bounds):
    if not value or len(value) > MAX_VALUE:
        return False
    tokens, end = [], 0
    for match in PATH_TOKEN.finditer(value):
        if not re.fullmatch(r'[\s,]*', value[end:match.start()]):
            return False
        tokens.append(match.group()); end = match.end()
        if len(tokens) > 512:
            return False
    if not re.fullmatch(r'[\s,]*', value[end:]) or not tokens or tokens[0] not in ('M', 'm'):
        return False
    i = 0; x = y = 0.0; start_x = start_y = 0.0
    while i < len(tokens):
        command = tokens[i]
        if command not in 'MmLlHhVvZz' or len(command) != 1:
            return False
        i += 1
        if command in 'Zz':
            x, y = start_x, start_y
            continue
        start = i
        while i < len(tokens) and tokens[i] not in 'MmLlHhVvZz':
            if not number(tokens[i]):
                return False
            i += 1
        count = i - start
        arity = 2 if command in 'MmLl' else 1
        if count == 0 or count % arity:
            return False
        values = [float(token) for token in tokens[start:i]]
        for offset in range(0, len(values), arity):
            relative = command.islower()
            if command in 'MmLl':
                nx, ny = values[offset:offset + 2]
                x, y = (x + nx, y + ny) if relative else (nx, ny)
            elif command in 'Hh':
                x = x + values[offset] if relative else values[offset]
            else:
                y = y + values[offset] if relative else values[offset]
            if not inside(x, y, bounds):
                return False
            if command in 'Mm' and offset == 0:
                start_x, start_y = x, y
    return True


def inspect_svg(data):
    """Return true only for the documented static subset; no publication decision."""
    if len(data) > MAX_SVG_BYTES or b'\0' in data or b'&' in data or b'<!' in data or b'<?' in data:
        return False
    try:
        text = data.decode('utf-8')
    except UnicodeError:
        return False
    # Namespace declarations are normally stripped by the XML parser.
    if len(re.findall(r'\bxmlns\s*=', text)) != 1 or re.search(r'\bxmlns:', text):
        return False
    try:
        root = ET.fromstring(text)
    except (ET.ParseError, ValueError, RecursionError):
        return False
    if root.tag != '{' + SVG_NS + '}svg':
        return False
    stack = [(root, 1)]; count = 0; text_count = 0
    required = {
        'svg': {'width', 'height', 'viewBox'},
        'g': set(),
        'rect': {'x', 'y', 'width', 'height', 'fill'},
        'circle': {'cx', 'cy', 'r', 'fill'},
        'path': {'d', 'fill'},
        'text': {'x', 'y', 'font-family', 'font-size', 'fill'},
    }
    if set(root.attrib) != required['svg'] or not viewbox(root.attrib['viewBox']):
        return False
    bounds = tuple(float(v) for v in re.split(r'[\s,]+', root.attrib['viewBox'].strip()))
    while stack:
        element, depth = stack.pop(); count += 1
        if count > MAX_NODES or depth > MAX_DEPTH or not isinstance(element.tag, str):
            return False
        prefix = '{' + SVG_NS + '}'
        if not element.tag.startswith(prefix):
            return False
        tag = element.tag[len(prefix):]
        if tag not in required or (tag == 'svg') != (element is root):
            return False
        if set(element.attrib) != required[tag] or any(len(v) > MAX_VALUE for v in element.attrib.values()):
            return False
        if element.tail and not element.tail.isspace():
            return False
        if tag == 'text':
            text_count += 1
            if (text_count > 1 or len(element) or element.text is None
                    or not 1 <= len(element.text) <= 80 or not element.text.isprintable()
                    or '%' in element.text or '\\' in element.text):
                return False
        elif element.text and not element.text.isspace():
            return False
        if tag not in ('svg', 'g') and len(element):
            return False
        for key, value in element.attrib.items():
            if key == 'viewBox':
                if not viewbox(value): return False
            elif key == 'd':
                if not path_data(value, bounds): return False
            elif key == 'fill':
                if not COLOR.fullmatch(value): return False
            elif key == 'font-family':
                if value not in ('sans-serif', 'serif', 'monospace'): return False
            elif key in ('width', 'height', 'r', 'font-size'):
                if not number(value, True): return False
            elif not number(value):
                return False
        if tag in ('rect', 'text'):
            x, y = float(element.attrib['x']), float(element.attrib['y'])
            if not inside(x, y, bounds): return False
            if tag == 'rect' and not inside(x + float(element.attrib['width']), y + float(element.attrib['height']), bounds):
                return False
        elif tag == 'circle':
            x, y, radius = (float(element.attrib[k]) for k in ('cx', 'cy', 'r'))
            if not inside(x - radius, y - radius, bounds) or not inside(x + radius, y + radius, bounds):
                return False
        stack.extend((child, depth + 1) for child in element)
    return True
