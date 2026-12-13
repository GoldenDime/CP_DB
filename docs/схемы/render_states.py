"""Render detailed state diagrams from their canonical DOT sources.

Requires Graphviz (dot) with a Cyrillic font, or Docker for the isolated fallback.
Both PNG and SVG are rendered from the same DOT; no second transition model.
"""
from pathlib import Path
import shutil
import subprocess

ROOT = Path(__file__).resolve().parent
PREFIXES = ('4. Конструирование - 08', '4. Конструирование - 09')


def main():
    sources = [next(ROOT.glob(prefix + '*.dot')) for prefix in PREFIXES]
    dot = shutil.which('dot')
    if dot:
        for source in sources:
            for kind in ('png', 'svg'):
                subprocess.run([dot, '-T' + kind, str(source), '-o', str(source.with_suffix('.' + kind))], check=True)
    else:
        # Only the explicit input filenames are passed as positional shell args.
        subprocess.run([
            'docker', 'run', '--rm', '-v', str(ROOT) + ':/diagrams',
            'alpine:3.20', 'sh', '-ec',
            'apk add --no-cache graphviz ttf-dejavu >/dev/null; '
            'for source do '
            'dot -Tpng "/diagrams/$source" -o "/diagrams/${source%.dot}.png"; '
            'dot -Tsvg "/diagrams/$source" -o "/diagrams/${source%.dot}.svg"; '
            'done', 'render-states', *[source.name for source in sources],
        ], check=True)
    print('Rendered detailed state diagrams from DOT: PNG and SVG')


if __name__ == '__main__':
    main()
