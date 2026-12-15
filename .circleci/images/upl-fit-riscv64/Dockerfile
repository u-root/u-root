# Copyright 2026 the u-root Authors. All rights reserved
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

FROM ubuntu:24.04 AS base

# Install dependencies
RUN apt-get update &&                          \
    apt-get install -y --no-install-recommends \
        ca-certificates                        \
        git;

RUN git clone --recursive https://github.com/tianocore/edk2 upl-fit;

RUN apt-get install -y --no-install-recommends \
        make             \
        python3          \
        python3-dev      \
        python3-pip      \
        gcc              \
        g++              \
        uuid-dev         \
        nasm             \
        bash             \
        libfdt-dev       \
        swig             \
        iasl             \
        gcc-riscv64-linux-gnu;

RUN pip3 install --break-system-packages pefile pylibfdt

# Fresh Conf/tools_def.txt compiles RISC-V with -Os, so -Werror treats
# maybe-uninitialized in FdtParserLib.c as a failure. The host build keeps
# an older tools_def without -Os and does not hit this.
SHELL ["/bin/bash", "-c"]
RUN cd upl-fit;                                                              \
    export GCC_RISCV64_PREFIX=riscv64-linux-gnu-;                            \
    source ./edksetup.sh;                                                    \
    make -C BaseTools;                                                       \
    python3 UefiPayloadPkg/UniversalPayloadBuild.py -a RISCV64 -t GCC        \
      -b DEBUG --Fit -DHAND_OFF_FDT_ENABLE=TRUE                              \
      --add_cc_flag=-Wno-error=maybe-uninitialized;                          \
    cp /upl-fit/Build/UefiPayloadPkgRISCV64/UniversalPayload.fit /UplFitRISCV64.fit;

FROM scratch
COPY --from=base /upl-fit/Build/UefiPayloadPkgRISCV64/UniversalPayload.fit /UplFitRISCV64.fit
