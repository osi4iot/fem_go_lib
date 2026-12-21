//go:build amgcl

// The conjugate gradient preconditioned by the algebraic multigrid of AMGCL (smoothed aggregation with the rigid body
// modes of the nodes, smoothed by Chebyshev), for the symmetric matrices of meshes of solids: amg.go.

#define AMGCL_NO_BOOST
#include <algorithm>
#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <exception>
#include <memory>
#include <numeric>
#include <vector>

#include <omp.h>
#if defined(__GLIBC__)
#include <malloc.h>
#endif

#include <amgcl/amg.hpp>
#include <amgcl/backend/builtin.hpp>
#include <amgcl/backend/builtin_hybrid.hpp>
#include <amgcl/coarsening/rigid_body_modes.hpp>
#include <amgcl/coarsening/smoothed_aggregation.hpp>
#include <amgcl/relaxation/chebyshev.hpp>
#include <amgcl/value_type/static_matrix.hpp>

#include "amg.h"

namespace {

// The threads of OpenMP sleep as soon as a loop ends, unless the environment says otherwise. By default libgomp makes
// them spin some 3 ms first: on a processor with hyper-threading and cores of two kinds (Intel since the 12th
// generation) the iterations then took three times longer (8 s against 2.8 for 900 k equations), with libgomp linked
// statically, as in the zips of the problemtype. It is set before libgomp reads it (a constructor of higher priority,
// where it is linked in the program; libomp of macOS reads it at its first loop); a libgomp shared reads it before.
__attribute__((constructor(101))) void sleepingThreads() {
    if (std::getenv("OMP_WAIT_POLICY") || std::getenv("GOMP_SPINCOUNT")) return;
#if defined(_WIN32)
    _putenv_s("OMP_WAIT_POLICY", "PASSIVE");
#else
    setenv("OMP_WAIT_POLICY", "PASSIVE", 0);
#endif
}

typedef amgcl::static_matrix<double, 3, 3> Block;
typedef amgcl::static_matrix<float, 3, 3> BlockF;
typedef amgcl::backend::builtin_hybrid<Block, int32_t, int64_t> Matrix;
// the preconditioner in single precision: half the memory, and the iterations stay in double
typedef amgcl::backend::builtin_hybrid<BlockF, int32_t, int64_t> Coarse;
typedef amgcl::amg<Coarse, amgcl::coarsening::smoothed_aggregation, amgcl::relaxation::chebyshev> AMG;
typedef AMG::build_matrix Scalar; // what it prepares its levels from

struct System {
    int64_t n;                  // the equations given
    int64_t m;                  // those of the matrix: three a node
    std::vector<int32_t> place; // of each equation given
    std::shared_ptr<Matrix::matrix> A;
    std::unique_ptr<AMG> P;
    int threads;
};

void message(char *to, int size, const char *text) {
    std::strncpy(to, text, size - 1);
    to[size - 1] = 0;
}

double dot(const std::vector<double> &a, const std::vector<double> &b) {
    double s = 0;
    const int64_t n = a.size();
#pragma omp parallel for reduction(+ : s)
    for (int64_t i = 0; i < n; ++i) s += a[i] * b[i];
    return s;
}

// Upper is the matrix given: the upper triangle by columns, the rows ascending. Its two triangles are written by rows, the
// columns ascending (place grows with the equation): what column j gives to its own row comes before what later columns do.
struct Upper {
    int64_t n, nodes;
    const int64_t *start;
    const int32_t *rows;
    const double *v;
    const int32_t *place;
    // A degree of freedom that a support holds is an equation alone, as stiff as the others of its node: alone has its
    // diagonal, 0 in those given.
    std::vector<double> alone;

    void hold() {
        for (int64_t j = 0; j < n; ++j) alone[place[j]] = v[start[j + 1] - 1]; // the diagonal is the last of its column
        std::vector<char> given(3 * nodes, 0);
        for (int64_t j = 0; j < n; ++j) given[place[j]] = 1;
        for (int64_t b = 0; b < nodes; ++b) {
            double most = 0;
            for (int c = 0; c < 3; ++c) most = std::max(most, alone[3 * b + c]);
            for (int c = 0; c < 3; ++c) alone[3 * b + c] = given[3 * b + c] ? 0 : most > 0 ? most : 1;
        }
    }

    std::shared_ptr<Scalar> scalar() const {
        const int64_t m = 3 * nodes;
        auto A = std::make_shared<Scalar>();
        A->set_size(m, m, true);
        for (int64_t j = 0; j < n; ++j)
            for (int64_t k = start[j]; k < start[j + 1]; ++k) {
                ++A->ptr[place[j] + 1];
                if (rows[k] != j) ++A->ptr[place[rows[k]] + 1];
            }
        for (int64_t i = 0; i < m; ++i)
            if (alone[i] != 0) A->ptr[i + 1] = 1;
        A->set_nonzeros(A->scan_row_sizes());
        std::vector<int64_t> next(A->ptr, A->ptr + m);
        auto put = [&](int32_t i, int32_t j, double x) {
            A->col[next[i]] = j;
            A->val[next[i]++] = float(x);
        };
        for (int64_t j = 0; j < n; ++j)
            for (int64_t k = start[j]; k < start[j + 1]; ++k) {
                put(place[j], place[rows[k]], v[k]);
                if (rows[k] != j) put(place[rows[k]], place[j], v[k]);
            }
        for (int64_t i = 0; i < m; ++i)
            if (alone[i] != 0) put(i, i, alone[i]);
        return A;
    }

    std::shared_ptr<Matrix::matrix> blocks() const {
        auto A = std::make_shared<Matrix::matrix>();
        A->set_size(nodes, nodes, true);
        std::vector<int64_t> next, at(nodes, -1), mirror(nodes, -1); // the blocks (b, c) and (c, b) of the node b at hand
        std::vector<int32_t> seen(nodes, -1), near;
        for (const bool fill : {false, true}) {
            if (fill) {
                A->set_nonzeros(A->scan_row_sizes());
                next.assign(A->ptr, A->ptr + nodes);
                std::fill(seen.begin(), seen.end(), -1);
            }
            int64_t j = 0;
            for (int32_t b = 0; b < nodes; ++b) {
                int64_t end = j; // the equations of the node are together
                near.assign(1, b);
                seen[b] = b;
                for (; end < n && place[end] / 3 == b; ++end)
                    for (int64_t k = start[end]; k < start[end + 1]; ++k) {
                        const int32_t c = place[rows[k]] / 3;
                        if (seen[c] != b) {
                            seen[c] = b;
                            near.push_back(c);
                        }
                    }
                if (!fill) {
                    A->ptr[b + 1] += near.size();
                    for (const int32_t c : near)
                        if (c != b) ++A->ptr[c + 1];
                    j = end;
                    continue;
                }
                std::sort(near.begin(), near.end());
                for (const int32_t c : near) {
                    A->col[at[c] = next[b]++] = c;
                    if (c != b) A->col[mirror[c] = next[c]++] = b;
                    else mirror[c] = at[c];
                    A->val[at[c]] = A->val[mirror[c]] = amgcl::math::zero<Block>();
                }
                for (; j < end; ++j)
                    for (int64_t k = start[j]; k < start[j + 1]; ++k) {
                        const int32_t i = place[rows[k]];
                        A->val[at[i / 3]](place[j] % 3, i % 3) = v[k];
                        A->val[mirror[i / 3]](i % 3, place[j] % 3) = v[k];
                    }
                for (int c = 0; c < 3; ++c)
                    if (alone[3 * b + c] != 0) A->val[at[b]](c, c) = alone[3 * b + c];
            }
        }
        return A;
    }
};

} // namespace

extern "C" void *amg_new(int64_t n, const int64_t *start, const int32_t *rows, const double *v, const int32_t *place,
                         int64_t nodes, const double *xyz, int threads, char *err, int errsize) {
    try {
        omp_set_num_threads(threads);
        std::unique_ptr<System> s(new System);
        s->n = n;
        s->threads = threads;
        const int64_t m = s->m = 3 * nodes;
        s->place.assign(place, place + n);
        Upper K{n, nodes, start, rows, v, place, std::vector<double>(m, 0.0)};
        K.hold();

        // the multigrid first, from a matrix in its own precision that it does not copy: what it takes to prepare it has
        // been given back when the matrix of the iterations is made
        AMG::params prm;
        prm.coarsening.aggr.eps_strong = 0;
        std::vector<double> x(xyz, xyz + m);
        prm.coarsening.nullspace.cols = amgcl::coarsening::rigid_body_modes(3, x, prm.coarsening.nullspace.B);
        s->P.reset(new AMG(K.scalar(), prm));
        s->A = K.blocks();
        return s.release();
    } catch (const std::exception &e) {
        message(err, errsize, e.what());
    } catch (...) {
        message(err, errsize, "unknown error");
    }
    return nullptr;
}

extern "C" int64_t amg_bytes(void *handle) {
    const System &s = *static_cast<System *>(handle);
    return s.P->bytes() + s.A->bytes();
}

extern "C" int amg_solve(void *handle, double *b, double tol, int maxiter, const int32_t *stop, int *iterations,
                         double *residual, char *err, int errsize) {
    System &s = *static_cast<System *>(handle);
    *iterations = 0;
    *residual = 0;
    try {
        omp_set_num_threads(s.threads);
        const int64_t m = s.m;
        std::vector<double> f(m, 0.0), x(m, 0.0), r, z(m), p(m, 0.0), q(m);
        for (int64_t i = 0; i < s.n; ++i) f[s.place[i]] = b[i];
        r = f;
        const double size = std::sqrt(dot(f, f));
        if (size == 0) return AMG_OK; // b is the solution
        if (!std::isfinite(size)) return AMG_BROKEN;
        double rho = 0, last = INFINITY;
        bool fresh = true; // the direction begins again
        for (int it = 0; it < maxiter; ++it) {
            if (__atomic_load_n(stop, __ATOMIC_RELAXED)) return AMG_STOPPED;
            s.P->apply(r, z);
            const double now = dot(r, z);
            if (!std::isfinite(now)) return AMG_BROKEN;
            if (now <= 0) return AMG_INDEFINITE;
            const double beta = fresh ? 0 : now / rho;
            fresh = false;
            rho = now;
#pragma omp parallel for
            for (int64_t i = 0; i < m; ++i) p[i] = z[i] + beta * p[i];
            amgcl::backend::spmv(1.0, *s.A, p, 0.0, q);
            const double curvature = dot(p, q);
            if (!std::isfinite(curvature)) return AMG_BROKEN;
            if (curvature <= 0) return AMG_INDEFINITE;
            const double alpha = rho / curvature;
#pragma omp parallel for
            for (int64_t i = 0; i < m; ++i) {
                x[i] += alpha * p[i];
                r[i] -= alpha * q[i];
            }
            *iterations = it + 1;
            *residual = std::sqrt(dot(r, r)) / size;
            if (*residual > tol) continue;
            // the residual carried along drifts from the true one in an ill-conditioned matrix
            amgcl::backend::residual(f, *s.A, x, r);
            *residual = std::sqrt(dot(r, r)) / size;
            if (*residual <= 2 * tol) {
                for (int64_t i = 0; i < s.n; ++i) b[i] = x[s.place[i]];
                return AMG_OK;
            }
            if (*residual > 0.5 * last) return AMG_SLOW; // it is at what double precision gives
            last = *residual;
            fresh = true;
        }
        return AMG_SLOW;
    } catch (const std::exception &e) {
        message(err, errsize, e.what());
    } catch (...) {
        message(err, errsize, "unknown error");
    }
    return AMG_FAILED;
}

// What the multigrid took goes back to the system: glibc keeps the memory freed in the arenas of the threads of OpenMP,
// and the results that follow would take more of it.
extern "C" void amg_free(void *handle) {
    delete static_cast<System *>(handle);
#if defined(__GLIBC__)
    malloc_trim(0);
#endif
}
