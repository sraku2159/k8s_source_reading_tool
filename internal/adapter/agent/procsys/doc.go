// Package procsys は、コンテナの中では読むだけになっている /proc/sys のうち、名前を指定した sysctl のファイルだけを
// 書けるようにする。Linux でだけ動く。
//
// コンテナの /proc/sys は、読むだけの bind mount になっている。同じファイルをその場所に bind mount し直し、読むだけの
// 指定を外すと、そのファイルだけが書ける。ほかの sysctl は書けないまま残る。値は変えない。CAP_SYS_ADMIN が要る。
//
// mount はコンテナの mount namespace の中だけに効き、コンテナを起動し直すと消えるので、エージェントの起動のたびに呼ぶ。
package procsys
