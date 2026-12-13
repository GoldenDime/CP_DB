"""Build the Kotlin client and package its verified static site for Compose."""
import gzip
import hashlib
from pathlib import Path
import subprocess
import tarfile
import tempfile

FRONTEND = Path(__file__).resolve().parent
PROJECT = FRONTEND / "Баллы МАИ котлин демо"
RELEASE = FRONTEND / "release"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def source_manifest():
    sources = {
        Path("gradlew"),
        Path("build.gradle.kts"),
        Path("settings.gradle.kts"),
        Path("gradle.properties"),
    }
    for directory in ("src", "gradle", "kotlin-js-store"):
        sources.update(path.relative_to(PROJECT) for path in (PROJECT / directory).rglob("*") if path.is_file())
    return "".join(f"{digest(PROJECT / path)}  ./{path.as_posix()}\n" for path in sorted(sources, key=lambda x: x.as_posix()))


def main():
    before = source_manifest()
    subprocess.run(["./gradlew", "--no-daemon", "--no-watch-fs", "jvmTest", "wasmJsBrowserDistribution"], cwd=PROJECT, check=True)
    if source_manifest() != before:
        raise RuntimeError("Client source files changed during the build. Run again.")
    assets = PROJECT / "build/dist/wasmJs/productionExecutable"
    for required in ("index.html", "mai-points.js", "loader.js", "loading.css"):
        if not (assets / required).is_file():
            raise RuntimeError(f"Missing release file: {required}")
    if not any(assets.glob("*.wasm")):
        raise RuntimeError("The production distribution is missing its Wasm binary")
    RELEASE.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=RELEASE) as tmp:
        bundle = Path(tmp) / "site.tar.gz"
        with bundle.open("wb") as stream, gzip.GzipFile(filename="", fileobj=stream, mode="wb", mtime=0) as compressed:
            with tarfile.open(fileobj=compressed, mode="w") as archive:
                for file in sorted(assets.rglob("*")):
                    if file.is_file():
                        info = tarfile.TarInfo(file.relative_to(assets).as_posix())
                        info.size = file.stat().st_size
                        info.mode = 0o644
                        with file.open("rb") as data:
                            archive.addfile(info, data)
        checksum = digest(bundle)
        bundle.replace(RELEASE / bundle.name)
        (RELEASE / "bundle.sha256").write_text(f"{checksum}  site.tar.gz\n", encoding="utf-8")
        (RELEASE / "sources.sha256").write_text(before, encoding="utf-8")


if __name__ == "__main__":
    main()
