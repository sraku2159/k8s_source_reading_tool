// monaco-yaml の web worker。monaco-yaml のファイルを直に ?worker で読むと Vite で動かないことがあるので、
// 自分のファイルから読む（monaco-yaml の README の FAQ「Why doesn't it work with Vite?」）。
import "monaco-yaml/yaml.worker.js";
