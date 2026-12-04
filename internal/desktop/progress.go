package desktop

type trackProgress struct {
	downloaded [2]int64
	total      [2]int64
}

func (p *trackProgress) update(track int, downloaded, total int64) (int64, int64) {
	p.downloaded[track] = downloaded
	p.total[track] = total
	if p.total[0] <= 0 || p.total[1] <= 0 {
		return 0, 0
	}
	sum := p.total[0] + p.total[1]
	if sum <= 0 || p.downloaded[0] > p.total[0] || p.downloaded[1] > p.total[1] {
		return 0, 0
	}
	return p.downloaded[0] + p.downloaded[1], sum
}
