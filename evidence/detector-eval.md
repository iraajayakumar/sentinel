# Demo Detector Evaluation

Ground truth cases: 20 positive, 20 decoy. Metrics are computed from the generated labels and detector outputs for this run.

| Detector | Precision | Recall | F1 | Decoy false-positive rate | Median time-to-detect (ms) | TP | FP | FN |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Adaptive | 1.0000 | 0.2000 | 0.3333 | 0.0000 | 60000 | 4 | 0 | 16 |
| Static threshold | 0.1739 | 0.6000 | 0.2697 | 0.3500 | 0 | 12 | 57 | 8 |
