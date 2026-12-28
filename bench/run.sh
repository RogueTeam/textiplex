#!/bin/sh
# Compares textiplex with Bluge and Bleve, and leaves the results in out.txt,
# which git ignores. Run it from the root of the repository, with nothing else
# running on the machine:
#
#   sh bench/run.sh        the comparison, with 100,000 articles of Wikipedia. It
#                          takes 11 minutes on a laptop with 20 threads
#   sh bench/run.sh all    and also the benchmarks of textiplex by itself, 19
#                          minutes in total
#
# The first time it downloads the articles, a few hundred megabytes. The indexes
# go to $TMPDIR, or to /tmp.

if ! grep -qs '^module github.com/RogueTeam/textiplex/v2$' go.mod; then
	echo "Run this from the root of textiplex: sh bench/run.sh" >&2
	exit 1
fi

if ! [ -e bench/comparison/articles.txt ]; then
	(cd bench/comparison && go run ./download) || exit 1
fi

# bench <title> <directory> <go test arguments...>
bench() {
	echo
	echo "### $1"
	dir=$2
	shift 2
	(cd "$dir" && go test -run '^$' -benchmem -timeout 0 "$@") || echo "### FAILED"
}

{
	echo "### machine"
	date
	go version
	uname -srm
	lscpu | grep -E '^(Model name|CPU\(s\)|Core|Socket|CPU max|L2|L3)'
	grep MemTotal /proc/meminfo
	df -Th "${TMPDIR:-/tmp}"
	cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor /sys/kernel/mm/transparent_hugepage/enabled 2>/dev/null
	git log -1 --format='%h %s'
	wc -l -c bench/comparison/articles.txt

	# The engines take turns, and wait a little for the processor to cool down, so
	# that whatever else happens on the machine affects them alike
	for round in 1 2 3; do
		for engine in textiplex bluge_fork bluge_upstream bleve; do
			sleep 10
			bench "$engine index $round" "bench/$engine" -bench 'BenchmarkIndex$' -benchtime 1x .
		done
	done
	for engine in textiplex bluge_fork bluge_upstream bleve; do
		sleep 10
		bench "$engine search" "bench/$engine" -bench 'BenchmarkSearch$' -benchtime 5x .
	done

	if [ "$1" = all ]; then
		bench "textiplex by itself" . -bench . -skip Heavy -count 5 ./...
	fi

	echo
	echo "### end"
	date
} 2>&1 | tee out.txt

failed=$(grep -c '^### FAILED' out.txt)
echo
echo "The results are in out.txt, $failed sections failed"
