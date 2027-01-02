// The Go side of the Blood spike (issue #57): the shipped parser over the same
// list of files, printing the same lines.
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/muthuishere/ctx-optimize/internal/extract/code"
)

func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var langs []int
	var paths []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		id, p, _ := strings.Cut(l, "\t")
		n, _ := strconv.Atoi(id)
		langs, paths = append(langs, n), append(paths, p)
	}
	ctx := context.Background()
	e, err := code.NewEngine(ctx)
	if err != nil {
		panic(err)
	}
	out := make([]string, len(paths))
	workers, _ := strconv.Atoi(os.Getenv("WORKERS"))
	if workers == 0 {
		workers = 10 // what the product uses on a big machine
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			inst, err := e.NewInstance(ctx)
			if err != nil {
				panic(err)
			}
			for {
				i := int(next.Add(1)) - 1
				if i >= len(paths) {
					return
				}
				src, err := os.ReadFile(paths[i])
				if err != nil {
					out[i] = "unreadable " + paths[i]
					continue
				}
				if len(src) == 0 {
					out[i] = "0 0 " + paths[i]
					continue
				}
				nodes, err := inst.Parse(ctx, langs[i], src)
				if err != nil {
					out[i] = "0 " + err.Error() + " " + paths[i]
					continue
				}
				buf := binary.LittleEndian.AppendUint32(make([]byte, 0, 4+24*len(nodes)), uint32(len(nodes)))
				for _, n := range nodes {
					named := uint32(0)
					if n.Named {
						named = 1
					}
					for _, v := range [6]uint32{n.Symbol, n.Start, n.End, n.StartRow, n.EndRow, n.Depth<<1 | named} {
						buf = binary.LittleEndian.AppendUint32(buf, v)
					}
				}
				h := fnv.New64a()
				h.Write(buf)
				out[i] = fmt.Sprintf("%d %d %s", len(nodes), h.Sum64(), paths[i])
			}
		})
	}
	wg.Wait()
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	for _, l := range out {
		fmt.Fprintln(w, l)
	}
}
