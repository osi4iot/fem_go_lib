# AIJ urban wind environment benchmarks

Wind tunnel measurements of the benchmark cases of the Architectural Institute of Japan (AIJ), for `aij_test.go`.
They are the CSV files of the datasets, unchanged, under the licence CC BY 4.0
(https://creativecommons.org/licenses/by/4.0/).

- **Case H (112C)**: flow around a 1:1:2 building model (0.1 × 0.1 × 0.2 m), U_H = 3.23 m/s.
  `AF_caseH.csv` (the approaching flow) and `RS_caseH.csv` (U, V, W, the rms and k at z/H = 1/16, 1/4, 1/2 and on
  y = 0). Data: R. Yoshie and T. Tachibana; edited by Y. Tominaga, H. Kikumoto and T. Okaze.
  AIJ UWE Benchmark Dataset – Case H, Zenodo, https://doi.org/10.5281/zenodo.15429871.
  Yoshie, R. (2016), Wind Tunnel Experiment and Large Eddy Simulation of Pollutant/Thermal Dispersion in Non-isothermal
  Turbulent Boundary Layer, Adv Environ Wind Eng, 167–196, https://doi.org/10.1007/978-4-431-55912-2_9.
- **Case C (Blocks)**: flow within 3 × 3 cubes of D = 0.2 m, 0.2 m apart, the centre one 0, 1 or 2 D high, for the
  wind directions 0°, 22.5° and 45°. `AF_caseC.csv` (the approaching flow) and `RS_caseC.csv` (the scalar speed at
  z = 0.1 D). Data: Fujita Corporation. AIJ UWE Benchmark Dataset – Case C, Zenodo,
  https://doi.org/10.5281/zenodo.15401792.

See also the AIJ Guidebook for CFD Predictions of Urban Wind Environment,
https://www.aij.or.jp/jpn/publish/cfdguide/index_e.htm, and Kikumoto et al. (2026), Japan Architectural Review,
https://doi.org/10.1002/2475-8876.70083.
